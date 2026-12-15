//go:build e2e

package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// An image the web client uploads reaches the model when it is sent on a
// native route by the key the upload named: presign, PUT the bytes, post
// the key as an image part. History names the image by that key.
func TestNativeUploadedImageReachesModel(t *testing.T) {
	t.Parallel()
	up := fakeoai.New(t, fakeoai.Text("a red dot"))
	state := filepath.Join(t.TempDir(), "state")
	s := startServer(t, "server", sqliteEngine.dsn(t), state)
	preset := s.configureIn(up, "e2e", []string{"text", "image"})
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jUaUAAAAASUVORK5CYII=")
	if err != nil {
		t.Fatal(err)
	}

	var pre struct {
		UploadURL string            `json:"upload_url"`
		S3Key     string            `json:"s3_key"`
		Headers   map[string]string `json:"headers"`
	}
	s.call(http.MethodPost, "/api/files/presign-upload",
		map[string]any{"filename": "dot.png", "content_type": "image/png", "path": "images/uploaded"}, http.StatusOK, &pre)
	put, err := http.NewRequest(http.MethodPut, s.base+pre.UploadURL, bytes.NewReader(png))
	if err != nil {
		t.Fatal(err)
	}
	put.Header.Set("Content-Type", "image/png")
	for k, v := range pre.Headers {
		put.Header.Set(k, v)
	}
	resp, err := s.http.Do(put)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode/100 != 2 {
		t.Fatalf("PUT %s = %d %s (%v)", pre.UploadURL, resp.StatusCode, body, err)
	}

	var a admission
	s.call(http.MethodPost, "/api/trees", map[string]any{"key": key(), "agent": map[string]any{"preset_id": preset},
		"message": map[string]any{"parts": []map[string]any{
			{"t": "text", "text": "what is it"},
			{"t": "image", "key": pre.S3Key, "mime": "image/png"},
		}}}, http.StatusAccepted, &a)
	es := s.follow(a, "").toEnd(t)
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "a red dot" {
		t.Fatalf("image reply = %q, end %s", text(es), end.Raw)
	}

	want := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
	if got := imageURLs(t, up); len(got) != 1 || got[0] != want {
		t.Fatalf("upstream image URLs = %.80q, want the uploaded image inline", got)
	}
	check := func(s *proc) {
		t.Helper()
		h := s.checkReply(a.Branch, "a red dot", "completed")
		if len(h) != 2 || h[0].Body.Role != "user" || pre.S3Key == "" || h[1].Body.Origin.Run != a.Run {
			t.Fatalf("image turn %s: %s, key %q", a.Run, texts(h), pre.S3Key)
		}
		var named bool
		for _, p := range h[0].Body.Parts {
			named = named || p.Type == "image" && p.Key == pre.S3Key
		}
		if !named {
			t.Fatalf("first history node %+v does not name the image by %s", h[0].Body, pre.S3Key)
		}
	}
	check(s)
	s.kill()
	check(startServer(t, "reopened", s.dsn, state))
}

// imageURLs are the image URLs of every user message the upstream was sent.
func imageURLs(t *testing.T, up *fakeoai.Server) []string {
	t.Helper()
	var out []string
	for _, r := range up.ChatRequests() {
		var body struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatalf("upstream body: %v", err)
		}
		for _, m := range body.Messages {
			var parts []struct {
				ImageURL struct {
					URL string `json:"url"`
				} `json:"image_url"`
			}
			if json.Unmarshal(m.Content, &parts) != nil {
				continue // a string content holds no image
			}
			for _, p := range parts {
				if p.ImageURL.URL != "" {
					out = append(out, p.ImageURL.URL)
				}
			}
		}
	}
	return out
}
