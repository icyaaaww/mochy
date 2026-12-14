package localfs_test

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/testkit"
)

// A signed request the store fails on its own side answers a bare 500
// and logs the cause with the key once.
func TestHandlerLogsTheCauseOfA500(t *testing.T) {
	do := func(t *testing.T, c *http.Client, method, url string, h http.Header, body []byte) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, url, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		for k, v := range h {
			req.Header[k] = v
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(b)
	}
	logged := func(t *testing.T, logs *testkit.Logs, key, cause string) {
		t.Helper()
		if got := logs.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "blob/localfs") ||
			!strings.Contains(got, key) || !strings.Contains(got, cause) {
			t.Fatalf("log = %q, want one line with %s and %q", got, key, cause)
		}
	}

	t.Run("read of a damaged object", func(t *testing.T) {
		root := t.TempDir()
		s, srv := serve(t, root)
		if err := put(t, s, "keep/me", []byte("hello"), "text/plain"); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(filepath.Join(root, "obj", "dkeep", "fme"), 3); err != nil {
			t.Fatal(err)
		}
		sg, err := s.SignedURL(t.Context(), "keep/me", blob.SignOpts{Method: http.MethodGet, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		logs := testkit.CaptureLogs(t)
		if code, body := do(t, srv.Client(), http.MethodGet, sg.URL, nil, nil); code != 500 || body != "read failed\n" {
			t.Fatalf("= %d %q, want a bare 500", code, body)
		}
		logged(t, logs, "keep/me", "read header")
	})

	t.Run("upload with no room for its temp file", func(t *testing.T) {
		root := t.TempDir()
		s, srv := serve(t, root)
		tmp := filepath.Join(root, "tmp")
		if err := os.RemoveAll(tmp); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tmp, nil, 0o600); err != nil { // a file where the temp directory belongs
			t.Fatal(err)
		}
		body := []byte("payload")
		sg, err := s.SignedURL(t.Context(), "up/load", blob.SignOpts{Method: http.MethodPut, TTL: time.Minute,
			ContentType: "text/plain", Size: int64(len(body)), SHA256: sha256.Sum256(body)})
		if err != nil {
			t.Fatal(err)
		}
		logs := testkit.CaptureLogs(t)
		if code, resp := do(t, srv.Client(), http.MethodPut, sg.URL, sg.Headers, body); code != 500 || resp != "upload failed\n" {
			t.Fatalf("= %d %q, want a bare 500", code, resp)
		}
		logged(t, logs, "up/load", "create temp")
	})
}
