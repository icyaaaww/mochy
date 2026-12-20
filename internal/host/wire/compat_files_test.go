package wire

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

const filesAPI = "/api/v1/files/"

// testPNG is a small valid PNG; shade makes each call's bytes differ.
func testPNG(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: shade, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

type uploaded struct {
	S3Key string `json:"s3_key"`
	Meta  struct {
		Name        string `json:"name"`
		Size        int64  `json:"size"`
		ContentType string `json:"content_type"`
	} `json:"meta"`
}

// upload posts data to the old proxy upload as a multipart file.
func (p *compatProc) upload(name, contentType string, data []byte) uploaded {
	p.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="file"; filename="` + name + `"`}
	h["Content-Type"] = []string{contentType}
	part, err := mw.CreatePart(h)
	if err != nil {
		p.t.Fatal(err)
	}
	part.Write(data)
	mw.WriteField("path", "images/uploaded")
	mw.Close()
	req := p.request(http.MethodPost, filesAPI+"upload-to-s3", nil)
	req.Body = io.NopCloser(&body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var out uploaded
	p.do(req, http.StatusOK, &out)
	return out
}

// do sends req and decodes a JSON answer into out (nil skips).
func (p *compatProc) do(req *http.Request, want int, out any) {
	p.t.Helper()
	resp, err := testClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != want {
		p.t.Fatalf("%s %s = %d %s, want %d", req.Method, req.URL.Path, resp.StatusCode, b, want)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			p.t.Fatalf("%s %s: %s: %v", req.Method, req.URL.Path, b, err)
		}
	}
}

// imageChat is an old chat body whose message is text and parts.
func (p *compatProc) imageChat(runID, text string, parts ...map[string]any) map[string]any {
	b := p.chat(runID, "", text)
	content := []any{map[string]any{"type": "text", "text": text}}
	for _, part := range parts {
		content = append(content, part)
	}
	b["messages"] = []any{map[string]any{"role": "user", "content": content}}
	return b
}

func s3Part(key string) map[string]any {
	return map[string]any{"type": "s3_key", "s3Key": key, "mimeType": "image/png"}
}

// ownerOf is the owner segment of an attachment key u/<owner>/...
func ownerOf(t *testing.T, key string) string {
	t.Helper()
	parts := strings.SplitN(key, "/", 3)
	if len(parts) != 3 || parts[0] != "u" {
		t.Fatalf("key %q is not owner partitioned", key)
	}
	return parts[1]
}

// dataURLs are the image_url URLs of every upstream request body.
func dataURLs(t *testing.T, up *fakeoai.Server) []string {
	t.Helper()
	var out []string
	for _, r := range up.Requests() {
		var body struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			continue
		}
		for _, m := range body.Messages {
			var parts []struct {
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if json.Unmarshal(m.Content, &parts) != nil {
				continue
			}
			for _, part := range parts {
				if part.ImageURL.URL != "" {
					out = append(out, part.ImageURL.URL)
				}
			}
		}
	}
	return out
}

// A presigned PUT followed by a chat naming that key: the PUT under
// /api/blob/ lands, and the model gets the image as a base64 data URL
// (localfs has no public URL).
func TestCompatPresignedImageReachesModelInline(t *testing.T) {
	t.Parallel()
	for _, measured := range []bool{true, false} {
		t.Run(fmt.Sprintf("measured=%v", measured), func(t *testing.T) {
			matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
				up := fakeoai.New(t, fakeoai.Reply{Content: []string{"a red dot"}})
				p := newCompatProc(t, db)
				p.start()
				p.configureModel(up, []string{"text", "image"})
				data := testPNG(t, 200)
				sum := sha256.Sum256(data)
				var pre struct {
					UploadURL string            `json:"upload_url"`
					S3Key     string            `json:"s3_key"`
					ExpiresIn int               `json:"expires_in"`
					Headers   map[string]string `json:"headers"`
				}
				req := map[string]any{"filename": "dot.png", "content_type": "image/png", "path": "images/uploaded"}
				if measured {
					req["size"], req["sha256"] = len(data), hex.EncodeToString(sum[:])
				}
				p.call(http.MethodPost, filesAPI+"presign-upload", req, http.StatusOK, &pre)
				if !strings.HasPrefix(pre.UploadURL, "/api/blob/") || pre.ExpiresIn <= 0 {
					t.Fatalf("presign = %+v, want a signed PUT under /api/blob/", pre)
				}
				if measured {
					if !strings.HasPrefix(pre.S3Key, "u/"+ownerOf(t, pre.S3Key)+"/o/") {
						t.Fatalf("s3_key = %q, want unified object key layout", pre.S3Key)
					}
				} else if !strings.HasPrefix(pre.S3Key, "u/"+ownerOf(t, pre.S3Key)+"/images/uploaded/") || !strings.HasSuffix(pre.S3Key, ".png") {
					t.Fatalf("s3_key = %q, want legacy chat image layout", pre.S3Key)
				}
				put, err := http.NewRequestWithContext(t.Context(), http.MethodPut, p.srv.URL+pre.UploadURL, bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				if measured {
					for k, v := range pre.Headers {
						put.Header.Set(k, v)
					}
				} else {
					put.Header.Set("Content-Type", "image/png")
				}
				p.do(put, http.StatusCreated, nil)

				fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.imageChat("run-img", "what is it", s3Part(pre.S3Key)))).rest()
				if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
					t.Fatalf("chat ended %v (%v)", end.ev, types(fs))
				}
				want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
				if urls := dataURLs(t, up); len(urls) != 1 || urls[0] != want {
					t.Fatalf("upstream image URLs = %.80q, want the image inline", urls)
				}
			})
		})
	}
}

// Four s3_key images are accepted (they do not count toward the binary
// bytes); history shows each by its bytes, as the old one on a store
// without public URLs, and keeps its s3_key in extra; a fifth image
// is binary_part_too_many; another owner's prefix and a traversal are
// refused with the old codes and the opaque text (chat row 27, platform
// row 11).
func TestCompatS3KeyImages(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{"four"}})
		p := newCompatProc(t, db)
		p.start()
		p.configureModel(up, []string{"text", "image"})
		var parts []map[string]any
		for i := range 4 {
			parts = append(parts, s3Part(p.upload("p"+strconv.Itoa(i)+".png", "image/png", testPNG(t, uint8(i))).S3Key))
		}
		key := parts[0]["s3Key"].(string)
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.imageChat("run-four", "four", parts...))).rest()
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("four images ended %v (%v)", end.ev, types(fs))
		}
		if n := len(dataURLs(t, up)); n != 4 {
			t.Fatalf("upstream got %d images, want 4", n)
		}
		session, _ := fs[0].ev["sessionId"].(string)
		checkInlineHistory(t, p, session, key, testPNG(t, 0))

		owner := ownerOf(t, key)
		for _, c := range []struct {
			name, code, text string
			parts            []map[string]any
		}{
			{"fifth image", "binary_part_too_many", "too many binary parts: max 4", append(parts, s3Part(key))},
			{"another owner", "forbidden", "invalid s3 key",
				[]map[string]any{s3Part(strings.Replace(key, "u/"+owner+"/", "u/"+owner+"0/", 1))}},
			{"traversal", "invalid_content_format", "invalid s3 key", []map[string]any{s3Part("u/" + owner + "/../x.png")}},
			{"svg", "binary_mime_unsupported", "unsupported image mimeType: image/svg+xml",
				[]map[string]any{{"type": "s3_key", "s3Key": key, "mimeType": "image/svg+xml"}}},
		} {
			var out map[string]string
			p.call(http.MethodPost, "/api/v1/chat", p.imageChat("run-"+c.code, "x", c.parts...), http.StatusBadRequest, &out)
			if out["code"] != c.code || out["error"] != c.text {
				t.Errorf("%s = %v, want %s %q", c.name, out, c.code, c.text)
			}
		}
	})
}

// checkSignedHistory wants the session's user message to show key as
// {type:image_url, image:{url: a signed GET, extra:{s3_key}}} (fe
// sessionInbox.test.ts:186) whose URL serves the image.
// checkInlineHistory: the history image with s3_key key carries want as
// base64data and no URL (old downloadSingle, s15 golden).
func checkInlineHistory(t *testing.T, p *compatProc, session, key string, want []byte) {
	t.Helper()
	var h struct {
		Messages []struct {
			Role  string `json:"role"`
			Parts []struct {
				Type  string `json:"type"`
				Image *struct {
					URL    *string        `json:"url"`
					Base64 string         `json:"base64data"`
					Extra  map[string]any `json:"extra"`
				} `json:"image"`
			} `json:"user_input_multi_content"`
		} `json:"messages"`
	}
	p.call(http.MethodGet, sessions+session, nil, http.StatusOK, &h)
	for _, m := range h.Messages {
		for _, part := range m.Parts {
			if part.Image == nil || part.Image.Extra["s3_key"] != key {
				continue
			}
			got, err := base64.StdEncoding.DecodeString(part.Image.Base64)
			if part.Type != "image_url" || part.Image.URL != nil || err != nil || !bytes.Equal(got, want) {
				t.Fatalf("history image = %+v (%v), want the stored bytes inline and no URL", part.Image, err)
			}
			return
		}
	}
	t.Fatalf("history has no image with s3_key %s: %+v", key, h.Messages)
}

// A binary part is stored by key before admission and reaches the model
// inline; on a text-only conversational model an image is admitted and folded
// to an addressable text note (zero image_url parts); on a pure-image T2I
// model an image is model_image_unsupported 400; an undecodable binary is
// binary_decode_failed.
func TestCompatBinaryImages(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{"seen"}})
		p := newCompatProc(t, db)
		p.start()
		p.configureModel(up, []string{"text", "image"})
		data := testPNG(t, 9)
		b64 := base64.StdEncoding.EncodeToString(data)
		bin := map[string]any{"type": "binary", "mimeType": "image/png", "data": b64}
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.imageChat("run-bin", "look", bin))).rest()
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("binary image ended %v (%v)", end.ev, types(fs))
		}
		if urls := dataURLs(t, up); len(urls) != 1 || urls[0] != "data:image/png;base64,"+b64 {
			t.Fatalf("upstream image URLs = %.80q", urls)
		}
		var out map[string]string
		bad := map[string]any{"type": "binary", "mimeType": "image/png", "data": "%%%"}
		p.call(http.MethodPost, "/api/v1/chat", p.imageChat("run-bad", "x", bad), http.StatusBadRequest, &out)
		if out["code"] != "binary_decode_failed" {
			t.Fatalf("undecodable binary = %v", out)
		}
	})
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Reply{Content: []string{"noted"}})
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		key := p.upload("a.png", "image/png", testPNG(t, 1)).S3Key
		fs := p.open(p.request(http.MethodPost, "/api/v1/chat", p.imageChat("run-text", "x", s3Part(key)))).rest()
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("text-only conversational image ended %v (%v)", end.ev, types(fs))
		}
		if urls := dataURLs(t, up); len(urls) != 0 {
			t.Fatalf("text-only model received %d image URLs, want 0 (folded to text note)", len(urls))
		}
		if reqs := up.ChatRequests(); len(reqs) == 0 || !strings.Contains(string(reqs[0].Body), "attachment:/") {
			t.Fatalf("text-only model request lacks folded attachment note: %d reqs", len(reqs))
		}
		// Pure-image T2I model (in: ["text"], out: ["image"]) still rejects images with 400 model_image_unsupported.
		var ch, m struct {
			ID      string `json:"id"`
			Version int    `json:"version"`
		}
		p.call(http.MethodPost, "/api/channels", map[string]any{"name": "fake-t2i", "base_url": up.URL(), "format": "openai",
			"location": map[string]any{"kind": "server"}, "key": map[string]any{"plain": "sk-t2i"}}, http.StatusCreated, &ch)
		p.call(http.MethodPost, "/api/catalog", map[string]any{"name": "T2I", "capabilities": map[string]any{
			"in": []string{"text"}, "out": []string{"image"}}}, http.StatusCreated, &m)
		var t2iModel struct {
			ID string `json:"id"`
		}
		p.call(http.MethodPost, "/api/catalog/"+m.ID+"/bind", map[string]any{"version": m.Version, "channel": ch.ID,
			"upstream": "t2i-upstream"}, http.StatusOK, &t2iModel)
		p.call(http.MethodPost, "/api/agents", map[string]any{"id": "t2i-agent", "spec": map[string]any{"name": "t2i",
			"instructions": "", "model": t2iModel.ID, "mode": "chat", "tool_groups": []string{}, "skills": []string{}}},
			http.StatusCreated, nil)
		p.agent = "t2i-agent"
		body := p.imageChat("run-t2i", "draw", s3Part(key))
		var out map[string]string
		p.call(http.MethodPost, "/api/v1/chat", body, http.StatusBadRequest, &out)
		if out["code"] != "model_image_unsupported" || !strings.HasSuffix(out["error"], "does not support image input") {
			t.Fatalf("image on a pure-image T2I model = %v", out)
		}
	})
}
