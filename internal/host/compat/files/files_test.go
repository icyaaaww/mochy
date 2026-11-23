package files

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
)

var now = time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)

// fakeStore records the declaration or upload it was given.
type fakeStore struct {
	got       filesdomain.Declared
	namedDir  string
	namedName string
	namedType string
	up        filesapp.UploadRequest
}

func (f *fakeStore) Presign(_ context.Context, o kernel.OwnerID, d filesdomain.Declared) (filesapp.Presigned, error) {
	f.got = d
	if d.Size > 10 {
		return filesapp.Presigned{}, fmt.Errorf("%w: %d > 10", filesdomain.ErrTooLarge, d.Size)
	}
	h := http.Header{}
	h.Set("Content-Type", d.MediaType)
	h.Set("X-Blob-Sha256", d.Hash.String())
	return filesapp.Presigned{Key: "u/" + string(o) + "/images/uploaded/x.png",
		Signed: filesapp.Signed{URL: "/api/blob/k?sig=s", Headers: h, ExpiresAt: now.Add(15 * time.Minute)}}, nil
}

func (f *fakeStore) PresignNamed(_ context.Context, o kernel.OwnerID, dir, name, mediaType string) (filesapp.Presigned, error) {
	f.namedDir, f.namedName, f.namedType = dir, name, mediaType
	h := http.Header{}
	if mediaType != "" {
		h.Set("Content-Type", mediaType)
	}
	return filesapp.Presigned{Key: filesdomain.NamedKey(o, dir, name),
		Signed: filesapp.Signed{URL: "/api/blob/named?sig=s", Headers: h, ExpiresAt: now.Add(15 * time.Minute)}}, nil
}

func (f *fakeStore) Upload(_ context.Context, r filesapp.UploadRequest) (filesapp.ObjectMeta, error) {
	f.up = r
	return filesapp.ObjectMeta{Key: filesdomain.NamedKey(r.Actor.Owner, r.Dir, r.Filename), Size: int64(len(r.Data)),
		Name: filesdomain.SanitizeFilename(r.Filename)}, nil
}

func (f *fakeStore) Sign(context.Context, kernel.OwnerID, string) (filesapp.Signed, error) {
	return filesapp.Signed{}, filesdomain.ErrForbiddenKey
}

func presign(t *testing.T, f *fakeStore, body string) (int, map[string]any) {
	t.Helper()
	d := &deps{files: f, clock: logicalclock.New(now), log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	r := httptest.NewRequest(http.MethodPost, "/v1/files/presign-upload", strings.NewReader(body))
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "u1"}))
	w := httptest.NewRecorder()
	d.presign(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%q: %v", w.Body.String(), err)
	}
	return w.Code, out
}

// The old presign body and errors, plus the size and sha256 a signed PUT
// binds: the response carries the headers the PUT must send.
func TestPresign(t *testing.T) {
	sha := strings.Repeat("ab", 32)
	for _, c := range []struct {
		name, body string
		status     int
		code, text string
	}{
		{"not json", `{`, http.StatusBadRequest, "invalid_input", ""},
		{"no filename", `{"content_type":"image/png"}`, http.StatusBadRequest, "invalid_input", "filename is required"},
		{"no size", `{"filename":"a.png","sha256":"` + sha + `"}`, http.StatusBadRequest, "invalid_input",
			"size and sha256 are required for a signed upload"},
		{"bad sha", `{"filename":"a.png","size":3,"sha256":"zz"}`, http.StatusBadRequest, "invalid_input",
			"size and sha256 are required for a signed upload"},
		{"too large", `{"filename":"a.png","size":11,"sha256":"` + sha + `"}`, http.StatusRequestEntityTooLarge,
			"file_too_large", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out := presign(t, &fakeStore{}, c.body)
			if code != c.status || out["code"] != c.code || c.text != "" && out["error"] != c.text {
				t.Fatalf("= %d %v, want %d %s %q", code, out, c.status, c.code, c.text)
			}
		})
	}
	f := &fakeStore{}
	code, out := presign(t, f, `{"filename":"../my pic.png","size":3,"sha256":"`+sha+`","path":"images/uploaded"}`)
	if code != http.StatusOK || out["upload_url"] != "/api/blob/k?sig=s" || out["s3_key"] != "u/u1/images/uploaded/x.png" ||
		out["expires_in"] != float64(900) {
		t.Fatalf("presign = %d %v", code, out)
	}
	if h, _ := out["headers"].(map[string]any); h["X-Blob-Sha256"] != sha || h["Content-Type"] != "application/octet-stream" {
		t.Fatalf("headers = %v", out["headers"])
	}
	if f.got.Name != "my_pic.png" || f.got.Size != 3 || f.got.MediaType != "application/octet-stream" {
		t.Fatalf("declared %+v", f.got)
	}

	// Unmeasured presign (no size or sha256) succeeds even with space == nil
	// (desktop with DisableCloudSpace).
	fn := &fakeStore{}
	code, out = presign(t, fn, `{"filename":"../pic.png","content_type":"image/png"}`)
	if code != http.StatusOK || out["upload_url"] != "/api/blob/named?sig=s" || out["s3_key"] != "u/u1/pic.png" {
		t.Fatalf("unmeasured presign = %d %v", code, out)
	}
	if fn.namedName != "pic.png" || fn.namedType != "image/png" {
		t.Fatalf("named presign args = (%q, %q, %q)", fn.namedDir, fn.namedName, fn.namedType)
	}
}
