package httpapi_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/blob/blobtest/s3server"
	"github.com/mochyai/mochy/internal/blob/s3"
	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/data"
	"github.com/mochyai/mochy/internal/files/domain"
	fileshttp "github.com/mochyai/mochy/internal/files/httpapi"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

const modelBase = "https://chat.example"

func (f *fixture) modelKeys(b app.Blobs, public bool, secret string) *app.Keys {
	f.t.Helper()
	cfg, err := f.cfg.WithModelURLs(modelBase+"/", kernel.NewSecret(secret))
	if err != nil {
		f.t.Fatal(err)
	}
	return app.NewKeys(f.db, f.bind, b, public, f.clock, cfg)
}

func modelRequest(h http.Handler, method, target, span string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if span != "" {
		r.Header.Set("Range", span)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestModelAttachmentReplay(t *testing.T) {
	matrix.One(t, []store.Migrations{data.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		f := newFixture(t, db, 1<<20, 1<<20)
		secret := strings.Repeat("a", 32)
		keys := f.modelKeys(f.blobs, false, secret)
		raw := strings.Repeat("0123456789", 10000)
		key, err := keys.PutImage(ctx, "owner", "image/png", strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if m, err := keys.Stat(ctx, "owner", key); err != nil || m.ModelInlineOnly {
			t.Fatalf("stable attachment not marked linkable: %v", err)
		}
		if m, err := f.keys.Stat(ctx, "owner", key); err != nil || !m.ModelInlineOnly {
			t.Fatalf("private attachment without a public route: %v", err)
		}
		if link, err := f.keys.ModelURL(ctx, "owner", key); err == nil || link != "" {
			t.Fatal("private browser link exposed as a public model URL")
		}
		link, err := keys.ModelURL(ctx, "owner", key)
		if err != nil || !strings.HasPrefix(link, modelBase+"/api/signed/model-attachment?token=") || !keys.ModelURLReachable() {
			t.Fatalf("model link = %q, %v", link, err)
		}
		if _, err := keys.ModelURL(ctx, "other", key); !errors.Is(err, domain.ErrForbiddenKey) {
			t.Fatalf("foreign key: %v", err)
		}
		if b, err := keys.HistoryBytesBounded(ctx, "owner", key, 1<<20); err != nil || string(b) != raw {
			t.Fatalf("private browser history: %d bytes, %v", len(b), err)
		}
		if s, err := keys.Sign(ctx, "owner", key); err != nil || !strings.HasPrefix(s.URL, "/api/blob/") || s.ExpiresAt.IsZero() {
			t.Fatalf("browser download = %+v, %v", s, err)
		}

		f.clock.AdvanceTo(f.clock.Now().Add(365 * 24 * time.Hour))
		restarted := f.modelKeys(f.blobs, false, secret)
		if next, err := restarted.ModelURL(ctx, "owner", key); err != nil || next != link {
			t.Fatalf("replayed link changed: %q, %v", next, err)
		}
		h := fileshttp.SignedHandler(fileshttp.Config{Keys: restarted})
		if h == nil {
			t.Fatal("read grants require no cloud-space upload route")
		}
		f.blobs.onOpen = func() { t.Error("HEAD opened a body") }
		w := modelRequest(h, http.MethodHead, link, "")
		f.blobs.onOpen = nil
		if w.Code != http.StatusOK || w.Body.Len() != 0 || w.Header().Get("Content-Length") != strconv.Itoa(len(raw)) {
			t.Fatalf("HEAD = %d, %v, %d bytes", w.Code, w.Header(), w.Body.Len())
		}
		w = modelRequest(h, http.MethodGet, link, "")
		if w.Code != http.StatusOK || w.Body.String() != raw || w.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("GET = %d, %v, %d bytes", w.Code, w.Header(), w.Body.Len())
		}
		w = modelRequest(h, http.MethodGet, link, "bytes=3-6")
		if w.Code != http.StatusPartialContent || w.Body.String() != "3456" || w.Header().Get("Content-Range") != "bytes 3-6/100000" {
			t.Fatalf("partial GET = %d, %v, %q", w.Code, w.Header(), w.Body.String())
		}
		w = modelRequest(h, http.MethodGet, link, "bytes=100000-")
		if w.Code != http.StatusRequestedRangeNotSatisfiable || w.Header().Get("Content-Range") != "bytes */100000" {
			t.Fatalf("invalid range = %d, %v", w.Code, w.Header())
		}
		if w := modelRequest(h, http.MethodPut, link, ""); w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("PUT = %d", w.Code)
		}
		rotated := f.modelKeys(f.blobs, false, strings.Repeat("b", 32))
		if w := modelRequest(fileshttp.SignedHandler(fileshttp.Config{Keys: rotated}), http.MethodGet, link, ""); w.Code != http.StatusNotFound {
			t.Fatalf("old grant after rotation = %d", w.Code)
		}
		if w := modelRequest(f.signed, http.MethodGet, link, ""); w.Code != http.StatusNotFound || f.keys.ModelURLReachable() {
			t.Fatalf("stable route disabled = %d", w.Code)
		}
		if fileshttp.SignedHandler(fileshttp.Config{Keys: f.keys}) != nil {
			t.Fatal("mounted disabled route without cloud space")
		}
		fallback := f.modelKeys(f.blobs, true, "")
		signed, err := fallback.ModelURL(ctx, "owner", key)
		if err != nil || !strings.HasPrefix(signed, "/api/blob/") || !strings.Contains(signed, "exp=") {
			t.Fatalf("default presign = %q, %v", signed, err)
		}
		if w := modelRequest(f.blobH, http.MethodGet, signed, ""); w.Code != http.StatusOK || w.Body.String() != raw {
			t.Fatalf("default download = %d, %d bytes", w.Code, w.Body.Len())
		}

		// The grant and committed metadata remain valid after the blob is lost.
		if err := f.blobs.Delete(ctx, key); err != nil {
			t.Fatal(err)
		}
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if w := modelRequest(h, method, link, ""); w.Code != http.StatusNotFound {
				t.Errorf("%s after blob deletion = %d, want 404", method, w.Code)
			}
		}
	})
}

func TestModelAttachmentScope(t *testing.T) {
	matrix.One(t, []store.Migrations{data.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		f := newFixture(t, db, 1024, 1024)
		keys := f.modelKeys(f.blobs, false, strings.Repeat("a", 32))
		h := fileshttp.SignedHandler(fileshttp.Config{Keys: keys, Space: f.space})
		var links []string
		for _, name := range []string{"first.html", "second.html"} {
			m, err := keys.Upload(ctx, app.UploadRequest{Actor: domain.Actor{Owner: "owner"}, Kind: app.UploadFile,
				Filename: name, MediaType: "text/html", Data: []byte(name)})
			if err != nil {
				t.Fatal(err)
			}
			link, err := keys.ModelURL(ctx, "owner", m.Key)
			if err != nil {
				t.Fatal(err)
			}
			links = append(links, link)
			w := modelRequest(h, http.MethodGet, link, "")
			if w.Code != http.StatusOK || w.Body.String() != name || w.Header().Get("Content-Type") != "application/octet-stream" ||
				!strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("active content response = %d, %v, %q", w.Code, w.Header(), w.Body.String())
			}
		}
		forged := links[0][:strings.LastIndex(links[0], ".")] + links[1][strings.LastIndex(links[1], "."):]
		for _, invalid := range []string{forged, links[0] + "x", app.ModelAttachmentPath} {
			if w := modelRequest(h, http.MethodGet, invalid, ""); w.Code != http.StatusNotFound {
				t.Fatalf("invalid grant = %d", w.Code)
			}
		}
		pending, err := keys.PresignNamed(ctx, "owner", "", "pending.png", "image/png")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := keys.ModelURL(ctx, "owner", pending.Key); !errors.Is(err, domain.ErrForbiddenKey) {
			t.Fatalf("uncommitted attachment = %v", err)
		}
		legacy := "u/owner/old.png"
		const raw = "legacy bytes"
		if _, err := f.blobs.Put(ctx, legacy, strings.NewReader(raw), blob.PutOpts{
			ContentType: "image/png", Size: int64(len(raw)), SHA256: blob.SHA256(domain.HashOf([]byte(raw))),
		}); err != nil {
			t.Fatal(err)
		}
		if m, err := keys.Stat(ctx, "owner", legacy); err != nil || !m.ModelInlineOnly {
			t.Fatalf("private legacy metadata = %+v, %v", m, err)
		}
		if link, err := keys.ModelURL(ctx, "owner", legacy); link != "" || err == nil {
			t.Fatalf("private legacy key = %q, %v", link, err)
		}
		for _, secret := range []string{"", strings.Repeat("a", 32)} {
			public := f.modelKeys(f.blobs, true, secret)
			if m, err := public.Stat(ctx, "owner", legacy); err != nil || m.ModelInlineOnly {
				t.Fatalf("public legacy metadata = %+v, %v", m, err)
			}
			link, err := public.ModelURL(ctx, "owner", legacy)
			if err != nil || !strings.HasPrefix(link, "/api/blob/") || !public.ModelURLReachable() {
				t.Fatalf("legacy presign = %q, %v", link, err)
			}
		}
	})
}

// The same committed object is served through the private object-store
// adapter with a synthetic loopback origin. Whole GET needs no prior HEAD.
func TestModelAttachmentPrivateObjectStore(t *testing.T) {
	s3server.Isolate(t)
	matrix.One(t, []store.Migrations{data.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		f := newFixture(t, db, 1024, 1024)
		const raw = "synthetic image"
		key, err := f.keys.PutImage(ctx, "owner", "image/png", strings.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/fixture/"+key || r.Header.Get("Range") != "" {
				t.Errorf("unexpected blob request %s %s", r.Method, r.URL.Path)
			}
			w.Header().Set("X-Amz-Meta-Sha256", sha256Hex([]byte(raw)))
			w.Header().Set("Content-Type", "image/png")
			if _, err := io.WriteString(w, raw); err != nil {
				t.Error(err)
			}
		}))
		defer origin.Close()
		b, err := s3.New(ctx, s3.Config{URL: "s3://fixture?use_path_style=true&endpoint=" + url.QueryEscape(origin.URL)})
		if err != nil {
			t.Fatal(err)
		}
		keys := f.modelKeys(b, b.Capabilities().PublicURLReachable, strings.Repeat("a", 32))
		link, err := keys.ModelURL(ctx, "owner", key)
		if err != nil {
			t.Fatal(err)
		}
		h := fileshttp.SignedHandler(fileshttp.Config{Keys: keys})
		if w := modelRequest(h, http.MethodGet, link, ""); w.Code != http.StatusOK || w.Body.String() != raw {
			t.Fatalf("object-store response = %d, %q", w.Code, w.Body.String())
		}
	})
}
