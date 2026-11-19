package containers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUploadBodyCap(t *testing.T) {
	const prefix = "--test-boundary\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\nContent-Type: text/plain\r\n\r\n"
	const suffix = "\r\n--test-boundary--\r\n"
	for _, n := range []int{1024, 1025} {
		f, h := newServer(t)
		content := strings.Repeat("x", n-len(prefix)-len(suffix))
		r := httptest.NewRequest(http.MethodPost, "/v1/files/upload?container_id=c1", strings.NewReader(prefix+content+suffix))
		r.Header.Set("Content-Type", "multipart/form-data; boundary=test-boundary")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		if n == 1024 {
			wantStatus(t, rec, http.StatusOK, `"path":"/root/a.txt"`)
			if f.uploads["a.txt"] != content {
				t.Fatalf("uploaded %d bytes, want %d", len(f.uploads["a.txt"]), len(content))
			}
		} else {
			wantStatus(t, rec, http.StatusRequestEntityTooLarge, `"code":"file_too_large"`)
			if len(f.uploads) != 0 {
				t.Fatal("oversized upload reached environment")
			}
		}
	}
}
