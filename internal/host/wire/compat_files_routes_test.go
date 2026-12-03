package wire

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// The old file routes' access rules (old file_handler_authz_test.go, on the
// routes this item serves): the owner gets a signed GET of their key,
// another owner's key and an unsafe key are refused, a missing key or
// filename is invalid_input, and an upload without a file is no_file.
func TestCompatFileRoutesAuthz(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		p.start()
		up := p.upload("../../etc/hello world.txt", "text/plain", []byte("hello"))
		if up.Meta.Name != "hello_world.txt" || up.Meta.Size != 5 || up.Meta.ContentType != "text/plain" {
			t.Fatalf("upload meta = %+v", up.Meta)
		}
		owner := ownerOf(t, up.S3Key)

		var dl struct {
			URL       string `json:"url"`
			ExpiresIn int    `json:"expires_in"`
		}
		p.call(http.MethodGet, filesAPI+"download-url?s3_key="+up.S3Key, nil, http.StatusOK, &dl)
		if !strings.HasPrefix(dl.URL, "/api/blob/") || dl.ExpiresIn <= 0 {
			t.Fatalf("download-url = %+v", dl)
		}
		resp, err := testClient.Get(p.srv.URL + dl.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Disposition"), "hello_world.txt") {
			t.Fatalf("signed GET = %d %q", resp.StatusCode, resp.Header.Get("Content-Disposition"))
		}

		foreign := strings.Replace(up.S3Key, "u/"+owner+"/", "u/"+owner+"0/", 1)
		for _, c := range []struct {
			name, query string
			status      int
			code, text  string
		}{
			{"another owner", foreign, http.StatusForbidden, "forbidden", "access denied: s3 key does not belong to caller"},
			{"traversal", "u/" + owner + "/../x", http.StatusBadRequest, "invalid_input", "unsafe s3_key: must not contain '..' or start with '/'"},
			{"absolute", "/u/" + owner + "/x", http.StatusBadRequest, "invalid_input", "unsafe s3_key: must not contain '..' or start with '/'"},
			{"missing", "", http.StatusBadRequest, "invalid_input", "s3_key query parameter is required"},
		} {
			var out map[string]string
			p.call(http.MethodGet, filesAPI+"download-url?s3_key="+c.query, nil, c.status, &out)
			if out["code"] != c.code || out["error"] != c.text {
				t.Errorf("%s = %v, want %s %q", c.name, out, c.code, c.text)
			}
		}

		// Old DownloadURL checks only the caller's prefix, so a key under it
		// that the store has no record of is signed as given.
		var unknown struct {
			URL       string `json:"url"`
			ExpiresIn int    `json:"expires_in"`
		}
		p.call(http.MethodGet, filesAPI+"download-url?s3_key=u/"+owner+"/files/NOPE", nil, http.StatusOK, &unknown)
		if !strings.HasPrefix(unknown.URL, "/api/blob/") || unknown.ExpiresIn <= 0 {
			t.Errorf("unknown own key download-url = %+v", unknown)
		}

		var out map[string]string
		p.call(http.MethodPost, filesAPI+"presign-upload", map[string]any{"content_type": "image/png"}, http.StatusBadRequest, &out)
		if out["code"] != "invalid_input" || out["error"] != "filename is required" {
			t.Errorf("presign without filename = %v", out)
		}
		req := p.request(http.MethodPost, filesAPI+"upload-to-s3", nil)
		req.Header.Set("Content-Type", "multipart/form-data; boundary=x")
		p.do(req, http.StatusBadRequest, &out)
		if out["code"] != "no_file" {
			t.Errorf("upload without a file = %v", out)
		}
	})
}

// Through wire.New the three file routes are served, not the fallback 404.
func TestCompatFileRoutesLinked(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		p := newCompatProc(t, db)
		for _, r := range []struct{ method, path string }{
			{http.MethodPost, filesAPI + "presign-upload"},
			{http.MethodPost, filesAPI + "upload-to-s3"},
			{http.MethodGet, filesAPI + "download-url"},
		} {
			var out map[string]string
			p.call(r.method, r.path, map[string]any{}, http.StatusBadRequest, &out)
			if out["code"] == "NOT_FOUND" {
				t.Errorf("%s %s is the fallback 404", r.method, r.path)
			}
		}
	})
}
