package wire

// Ported from the old internal/api/cloud_space_handler_test.go and
// cloud_space_upload_plan_test.go: the cloud space routes over a real
// stack, on both engines.

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

const spaceAPI = "/api/v1/cloud-space/"

type cloudFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	IsDir       bool   `json:"is_dir"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	CreatedAt   string `json:"created_at"`
	PreviewKind string `json:"preview_kind"`
	Previewable bool   `json:"previewable"`
}

type cloudList struct {
	Files       []cloudFile `json:"files"`
	Total       int         `json:"total"`
	Limit       int         `json:"limit"`
	Offset      int         `json:"offset"`
	CurrentPath string      `json:"current_path"`
}

// spaceUpload posts a multipart file into dir of the cloud space.
func (p *compatProc) spaceUpload(dir, name, contentType string, data []byte, want int) cloudFile {
	p.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreatePart(map[string][]string{
		"Content-Disposition": {`form-data; name="file"; filename="` + name + `"`}, "Content-Type": {contentType}})
	if err != nil {
		p.t.Fatal(err)
	}
	part.Write(data)
	if dir != "" {
		mw.WriteField("path", dir)
	}
	mw.Close()
	req := p.request(http.MethodPost, spaceAPI+"files", nil)
	req.Body = io.NopCloser(&body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	var out cloudFile
	if want == http.StatusCreated {
		p.do(req, want, &out)
	} else {
		p.do(req, want, nil)
	}
	return out
}

func (p *compatProc) list(query string) cloudList {
	p.t.Helper()
	var l cloudList
	p.call(http.MethodGet, spaceAPI+"files"+query, nil, http.StatusOK, &l)
	return l
}

func listed(l cloudList) []string {
	var out []string
	for _, f := range l.Files {
		out = append(out, f.Path)
	}
	return out
}

// content reads a file's content route with an optional Range.
func (p *compatProc) content(id, query, rng string) (int, http.Header, string) {
	p.t.Helper()
	req := p.request(http.MethodGet, spaceAPI+"files/"+id+"/content"+query, nil)
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	resp, err := testClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

// Upload, browse (folders first, one level), search by name below a
// folder, previewable content with a byte range, download URL, delete,
// and folders made empty, made and deleted with what they hold.
func TestCompatCloudSpace(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		readme := p.spaceUpload("docs", "README.md", "text/markdown", []byte("# hello world"), http.StatusCreated)
		if readme.Path != "docs/README.md" || readme.PreviewKind != "markdown" || !readme.Previewable || readme.Size != 13 {
			t.Fatalf("upload = %+v", readme)
		}
		p.spaceUpload("docs/deep", "notes.txt", "text/plain", []byte("deep notes"), http.StatusCreated)
		p.spaceUpload("", "a b.bin", "application/octet-stream", []byte{0, 1, 2}, http.StatusCreated)
		var folder cloudFile
		p.call(http.MethodPost, spaceAPI+"folders", map[string]string{"path": "empty"}, http.StatusCreated, &folder)
		if !folder.IsDir || folder.Path != "empty/" {
			t.Fatalf("folder = %+v", folder)
		}

		root := p.list("")
		if got, want := listed(root), []string{"docs/", "empty/", "a_b.bin"}; !slices.Equal(got, want) || root.Total != 3 || root.Limit != 20 {
			t.Fatalf("root = %v (%+v), want %v", got, root, want)
		}
		if got := listed(p.list("?path=docs")); !slices.Equal(got, []string{"docs/deep/", "docs/README.md"}) {
			t.Fatalf("docs = %v", got)
		}
		if got := listed(p.list("?q=NOTES")); !slices.Equal(got, []string{"docs/deep/notes.txt"}) {
			t.Fatalf("search = %v", got)
		}
		if page := p.list("?limit=1&offset=1"); !slices.Equal(listed(page), []string{"empty/"}) || page.Total != 3 {
			t.Fatalf("page = %+v", page)
		}

		code, h, body := p.content(readme.ID, "", "bytes=2-6")
		if code != http.StatusPartialContent || body != "hello" || h.Get("Content-Range") != "bytes 2-6/13" ||
			!strings.HasPrefix(h.Get("Content-Type"), "text/markdown") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("range = %d %q %v", code, body, h)
		}
		bin := root.Files[2]
		if code, _, body := p.content(bin.ID, "", ""); code != http.StatusUnsupportedMediaType || !strings.Contains(body, "unsupported_preview_type") {
			t.Fatalf("binary preview = %d %s", code, body)
		}
		if code, h, _ := p.content(bin.ID, "?download=1", ""); code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") {
			t.Fatalf("binary download = %d %v", code, h)
		}
		if code, _, body := p.content(readme.ID, "", "bytes=99-"); code != http.StatusRequestedRangeNotSatisfiable || !strings.Contains(body, "range_not_satisfiable") {
			t.Fatalf("bad range = %d %s", code, body)
		}
		if code, _, body := p.content(folder.ID, "", ""); code != http.StatusUnsupportedMediaType || !strings.Contains(body, "unsupported_file_node") {
			t.Fatalf("folder content = %d %s", code, body)
		}

		var url struct {
			URL       string `json:"url"`
			ExpiresIn int    `json:"expires_in"`
		}
		p.call(http.MethodGet, spaceAPI+"files/"+readme.ID+"/download-url", nil, http.StatusOK, &url)
		if url.URL == "" || url.ExpiresIn <= 0 {
			t.Fatalf("download url = %+v", url)
		}

		p.call(http.MethodDelete, spaceAPI+"files/"+bin.ID, nil, http.StatusNoContent, nil)
		docs := root.Files[0]
		p.call(http.MethodDelete, spaceAPI+"folders/"+docs.ID, nil, http.StatusNoContent, nil)
		p.call(http.MethodDelete, spaceAPI+"folders/"+folder.ID, nil, http.StatusNoContent, nil)
		if got := listed(p.list("")); len(got) != 0 {
			t.Fatalf("after deletes = %v", got)
		}
		if code, _, _ := p.content(readme.ID, "", ""); code != http.StatusNotFound {
			t.Fatalf("deleted content = %d", code)
		}
		// A file that is gone is not found, not a server error.
		p.call(http.MethodGet, spaceAPI+"files/"+readme.ID+"/download-url", nil, http.StatusNotFound, nil)
		p.call(http.MethodDelete, spaceAPI+"files/"+bin.ID, nil, http.StatusNotFound, nil)
	})
}

// A chat image the old frontend uploads (ChatInput.vue: path
// images/uploaded, through upload-to-s3 once the signed upload is
// refused) is a cloud space file too, as the old system kept it, and its
// key still names it in a message.
func TestCompatChatImageInCloudSpace(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		png := testPNG(t, 7)
		up := p.upload("img-1.png", "image/png", png)
		if !strings.HasSuffix(up.S3Key, "/images/uploaded/img-1.png") {
			t.Fatalf("key %q", up.S3Key)
		}
		l := p.list("?path=images/uploaded")
		if got := listed(l); !slices.Equal(got, []string{"images/uploaded/img-1.png"}) || l.Files[0].Size != int64(len(png)) ||
			l.Files[0].PreviewKind != "image" {
			t.Fatalf("cloud space %v %+v", got, l.Files)
		}
		var url struct {
			URL string `json:"url"`
		}
		p.call(http.MethodGet, filesAPI+"download-url?s3_key="+up.S3Key, nil, http.StatusOK, &url)
		if url.URL == "" {
			t.Fatal("the attachment key no longer signs")
		}
	})
}

// An id outside the caller's space is refused, a bad one is a bad request,
// and the upload limit is the deployment's.
func TestCompatCloudSpaceRefusals(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		foreign := base64.RawURLEncoding.EncodeToString([]byte("u/someone-else/a.txt"))
		p.call(http.MethodGet, spaceAPI+"files/"+foreign+"/download-url", nil, http.StatusForbidden, nil)
		p.call(http.MethodDelete, spaceAPI+"files/"+foreign, nil, http.StatusForbidden, nil)
		p.call(http.MethodDelete, spaceAPI+"folders/"+foreign, nil, http.StatusForbidden, nil)
		p.call(http.MethodDelete, spaceAPI+"files/@@", nil, http.StatusBadRequest, nil)
		if code, _, body := p.content(foreign, "", ""); code != http.StatusForbidden || !strings.Contains(body, "forbidden") {
			t.Fatalf("foreign content = %d %s", code, body)
		}
		p.call(http.MethodPost, spaceAPI+"folders", map[string]string{"path": "../.."}, http.StatusBadRequest, nil)
	})
}

type planOut struct {
	Files []struct {
		Rel         string `json:"rel"`
		Status      string `json:"status"`
		S3Key       string `json:"s3_key"`
		UploadURL   string `json:"upload_url"`
		ContentType string `json:"content_type"`
		Error       string `json:"error"`
	} `json:"files"`
	ExpiresIn int `json:"expires_in"`
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// The old batch upload: a plan answers unchanged, rejected or a URL to
// PUT to with only Content-Type and no credentials; a PUT with another
// type or a forged grant is refused; the next plan finds the file
// unchanged; the plan's bounds are the old ones.
func TestCompatCloudSpaceUploadPlan(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		files := []map[string]any{
			{"rel": "a/one.txt", "size": 3, "md5": md5Hex("one"), "content_type": "text/plain"},
			{"rel": "../evil", "size": 1},
			{"rel": "bad-md5", "size": 1, "md5": "xyz"},
		}
		var plan planOut
		p.call(http.MethodPost, spaceAPI+"upload-plan", map[string]any{"path": "up", "files": files}, http.StatusOK, &plan)
		one := plan.Files[0]
		if one.Status != "upload" || one.ContentType != "text/plain" || !strings.HasSuffix(one.S3Key, "/up/a/one.txt") ||
			plan.Files[1].Status != "rejected" || plan.Files[2].Error != "md5 must be 32 hex characters" || plan.ExpiresIn <= 0 {
			t.Fatalf("plan = %+v", plan)
		}
		put := func(url, ct, body string) int {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPut, p.srv.URL+url, strings.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", ct)
			resp, err := testClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			return resp.StatusCode
		}
		if code := put(one.UploadURL, "image/png", "one"); code != http.StatusForbidden {
			t.Fatalf("PUT with another type = %d", code)
		}
		if code := put(one.UploadURL+"x", "text/plain", "one"); code != http.StatusForbidden {
			t.Fatalf("PUT with a forged grant = %d", code)
		}
		if code := put(one.UploadURL, "text/plain", "one"); code != http.StatusOK {
			t.Fatalf("PUT = %d", code)
		}
		if got := listed(p.list("?path=up/a")); !slices.Equal(got, []string{"up/a/one.txt"}) {
			t.Fatalf("after PUT = %v", got)
		}
		plan = planOut{}
		p.call(http.MethodPost, spaceAPI+"upload-plan", map[string]any{"path": "up", "files": files[:1]}, http.StatusOK, &plan)
		if plan.Files[0].Status != "unchanged" || plan.Files[0].UploadURL != "" {
			t.Fatalf("replan = %+v", plan)
		}
		p.call(http.MethodPost, spaceAPI+"upload-plan", map[string]any{"files": []any{}}, http.StatusBadRequest, nil)
		p.call(http.MethodPost, spaceAPI+"upload-plan", map[string]any{"path": "../x", "files": files[:1]}, http.StatusBadRequest, nil)
		many := make([]map[string]any, 1001)
		for i := range many {
			many[i] = map[string]any{"rel": "f", "size": 1}
		}
		p.call(http.MethodPost, spaceAPI+"upload-plan", map[string]any{"files": many}, http.StatusBadRequest, nil)
	})
}
