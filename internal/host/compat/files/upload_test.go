package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob/localfs"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	storepkg "github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func uploadForm(t *testing.T, f *fakeStore, path, filename string) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if path != "" {
		if err := mw.WriteField("path", path); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	fw.Write([]byte("\x89PNG\r\n\x1a\nxx"))
	mw.Close()
	d := &deps{files: f, clock: logicalclock.New(now), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := httptest.NewRequest(http.MethodPost, "/v1/files/upload-to-s3", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "u1"}))
	w := httptest.NewRecorder()
	d.upload(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%q: %v", w.Body.String(), err)
	}
	return w.Code, out
}

// Old file_handler.go:279-283: the form's path and the file's name make
// the key (UserScopedS3KeyWithPath), and a name with nothing left is
// "uploaded_file".
func TestUploadKeyFromForm(t *testing.T) {
	for _, c := range []struct{ path, filename, dir, name, key string }{
		{"", "pixel.png", "", "pixel.png", "u/u1/pixel.png"},
		{"docs/a b", "my pic.png", "docs/a b", "my_pic.png", "u/u1/docs/a_b/my_pic.png"},
		{"", "__", "", "uploaded_file", "u/u1/uploaded_file"},
	} {
		f := &fakeStore{}
		code, out := uploadForm(t, f, c.path, c.filename)
		if code != http.StatusOK || out["s3_key"] != c.key {
			t.Errorf("%q %q: = %d %v, want s3_key %q", c.path, c.filename, code, out, c.key)
		}
		if f.up.Dir != c.dir || f.up.Filename != c.name {
			t.Errorf("%q %q: request dir %q name %q, want %q %q", c.path, c.filename, f.up.Dir, f.up.Filename, c.dir, c.name)
		}
		if m, _ := out["meta"].(map[string]any); m["name"] != c.name {
			t.Errorf("%q: meta %v", c.filename, out["meta"])
		}
	}
}

func postMultipart(t *testing.T, h http.Handler, path, filename string, payload []byte) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if path != "" {
		if err := mw.WriteField("path", path); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/v1/files/upload-to-s3", &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "u1"}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%q: %v", w.Body.String(), err)
	}
	return w.Code, out
}

func TestUploadUsesConfiguredLimit(t *testing.T) {
	matrix.Run(t, []storepkg.Migrations{filesdata.Migrations()}, func(t *testing.T, db storepkg.DB) {
		const customLimit int64 = 1000
		mux := realUploadAPI(t, db, customLimit, customLimit)

		// A file exactly at maxUpload succeeds even though multipart headers push
		// the raw HTTP body past maxUpload.
		exact := bytes.Repeat([]byte("a"), int(customLimit))
		code, out := postMultipart(t, mux, "docs", "exact.txt", exact)
		if code != http.StatusOK || out["s3_key"] != "u/u1/docs/exact.txt" {
			t.Fatalf("exact limit upload = %d %v", code, out)
		}

		// One byte over maxUpload is rejected with 413 naming the configured limit.
		wantMsg := fmt.Sprintf("file too large: max %d bytes", customLimit)
		code, out = postMultipart(t, mux, "docs", "over.txt", bytes.Repeat([]byte("a"), int(customLimit)+1))
		if code != http.StatusRequestEntityTooLarge || out["code"] != codeTooLarge || out["error"] != wantMsg {
			t.Fatalf("over limit upload = %d %v, want 413 %q", code, out, wantMsg)
		}

		// A body exceeding maxUpload + multipartHeadroom is stopped by MaxBytesReader
		// during form parsing and still reports the configured maxUpload.
		huge := bytes.Repeat([]byte("b"), int(customLimit)+multipartHeadroom+1024)
		code, out = postMultipart(t, mux, "docs", "huge.bin", huge)
		if code != http.StatusRequestEntityTooLarge || out["code"] != codeTooLarge || out["error"] != wantMsg {
			t.Fatalf("body over MaxBytesReader = %d %v, want 413 %q", code, out, wantMsg)
		}

		// A configured limit above the default 100 MiB is wired through Register
		// and reported accurately when the underlying store rejects a file.
		const largeLimit int64 = 200 << 20
		if largeLimit <= kit.MaxUploadBytes {
			t.Fatal("largeLimit must exceed default MaxUploadBytes")
		}
		largeMux := realUploadAPI(t, db, largeLimit, 4)
		code, out = postMultipart(t, largeMux, "", "five.txt", []byte("12345"))
		wantLargeMsg := fmt.Sprintf("file too large: max %d bytes", largeLimit)
		if code != http.StatusRequestEntityTooLarge || out["code"] != codeTooLarge || out["error"] != wantLargeMsg {
			t.Fatalf("store ErrTooLarge under 200MiB limit = %d %v, want 413 %q", code, out, wantLargeMsg)
		}
	})
}

// Only work scheduling is replaced; uploads use the real Space, SQL rows
// and local blob provider through the same Register path as the server.
type discardReclaims struct{}

func (discardReclaims) EnqueueTx(context.Context, storepkg.Tx, workapp.EnqueueReq) (workdomain.ItemID, bool, error) {
	return "", true, nil
}

func realUploadAPI(t *testing.T, db storepkg.DB, httpLimit, storageLimit int64) http.Handler {
	t.Helper()
	blobs, err := localfs.New(localfs.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = blobs.Close() })
	cfg, err := filesapp.DeploymentConfig(storageLimit, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	bind := filesapp.Binder{Rows: filesdata.Bind, Work: discardReclaims{}}
	clock := logicalclock.New(now)
	space := filesapp.NewSpace(db, bind, blobs, clock, cfg, []byte("test-key"), time.Minute)
	mux := http.NewServeMux()
	Register(mux, kit.Services{Space: space, Files: filesapp.NewKeys(db, bind, blobs, false, clock, cfg), Clock: clock, UploadLimit: httpLimit})
	return mux
}
