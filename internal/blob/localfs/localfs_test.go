package localfs_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/blob/localfs"
)

func put(t *testing.T, s blob.Store, key string, b []byte, ct string) error {
	t.Helper()
	_, err := s.Put(context.Background(), key, bytes.NewReader(b),
		blob.PutOpts{ContentType: ct, Size: int64(len(b)), SHA256: sha256.Sum256(b)})
	return err
}

func read(t *testing.T, s blob.Store, key string) []byte {
	t.Helper()
	rc, _, err := s.Get(context.Background(), key, blob.Whole)
	if err != nil {
		t.Fatalf("Get(%q): %v", key, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %q: %v", key, err)
	}
	return b
}

func fetch(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestLockAndRestart(t *testing.T) {
	root := t.TempDir()
	s, err := localfs.New(localfs.Config{Root: root, BaseURL: "/blob"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := put(t, s, "keep/me", []byte("hello"), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	sg, err := s.SignedURL(context.Background(), "keep/me", blob.SignOpts{Method: http.MethodGet, TTL: time.Hour})
	if err != nil {
		t.Fatalf("SignedURL: %v", err)
	}
	if _, err := localfs.New(localfs.Config{Root: root, BaseURL: "/blob"}); !errors.Is(err, localfs.ErrLocked) {
		t.Fatalf("second New = %v, want ErrLocked", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	again, srv := serve(t, root)
	if got := read(t, again, "keep/me"); string(got) != "hello" {
		t.Fatalf("after reopen Get = %q, want hello", got)
	}
	if code := fetch(t, srv.URL+sg.URL); code != http.StatusOK {
		t.Fatalf("URL signed before restart: status %d, want 200", code)
	}
}

func TestStartClearsTemp(t *testing.T) {
	root := t.TempDir()
	s, err := localfs.New(localfs.Config{Root: root})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s.Close()
	stray := filepath.Join(root, "tmp", "half-written")
	if err := os.WriteFile(stray, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "obj", "not-an-object"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = localfs.New(localfs.Config{Root: root})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	if _, err := os.Stat(stray); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp file survived start: %v", err)
	}
	for e, err := range s.List(context.Background(), "") {
		t.Fatalf("List yielded %+v, %v; want nothing", e, err)
	}
}

// The longest valid key, every byte escaped, makes a path far over macOS's
// PATH_MAX of 1024 bytes.
func TestLongestEscapedKey(t *testing.T) {
	s, _ := serve(t, t.TempDir())
	seg := strings.Repeat("é", blob.MaxSegmentLen/2)
	key := strings.TrimSuffix(strings.Repeat(seg+"/", 6), "/")
	if err := blob.ValidKey(key); err != nil {
		t.Fatalf("fixture invalid: %v", err)
	}
	if err := put(t, s, key, []byte("deep"), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if got := read(t, s, key); string(got) != "deep" {
		t.Fatalf("Get = %q, want deep", got)
	}
	var keys []string
	for e, err := range s.List(context.Background(), seg+"/"+seg+"/") {
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		keys = append(keys, e.Key)
	}
	if len(keys) != 1 || keys[0] != key {
		t.Fatalf("List = %q, want [%q]", keys, key)
	}
}

func TestListPrefixNoKeyCanMatch(t *testing.T) {
	s, _ := serve(t, t.TempDir())
	if err := put(t, s, "a/b", []byte("x"), "text/plain"); err != nil {
		t.Fatalf("Put: %v", err)
	}
	for _, prefix := range []string{"a//", "../", strings.Repeat("s", 300) + "/", "/a/"} {
		for e, err := range s.List(context.Background(), prefix) {
			t.Fatalf("List(%q) yielded %+v, %v; want nothing", prefix, e, err)
		}
	}
}

func TestContentTypeTooLong(t *testing.T) {
	s, _ := serve(t, t.TempDir())
	ct := "text/" + strings.Repeat("x", 600)
	if err := put(t, s, "ct/long", []byte("x"), ct); err == nil {
		t.Fatal("Put with a 605-byte content type succeeded")
	}
	_, err := s.SignedURL(context.Background(), "ct/long", blob.SignOpts{
		Method: http.MethodPut, TTL: time.Minute, ContentType: ct, Size: 1,
	})
	if err == nil {
		t.Fatal("SignedURL PUT with a 605-byte content type succeeded")
	}
	if _, err := s.Stat(context.Background(), "ct/long"); !errors.Is(err, blob.ErrNotFound) {
		t.Fatalf("Stat = %v, want ErrNotFound", err)
	}
}

func TestCapabilities(t *testing.T) {
	s, _ := serve(t, t.TempDir())
	if s.Capabilities().PublicURLReachable {
		t.Fatal("PublicURLReachable = true, want false")
	}
}

func TestSignedURLBase(t *testing.T) {
	for _, base := range []string{"/blob", "/blob/", "https://example.test/blob"} {
		s, err := localfs.New(localfs.Config{Root: t.TempDir(), BaseURL: base})
		if err != nil {
			t.Fatalf("New(%q): %v", base, err)
		}
		sg, err := s.SignedURL(context.Background(), "a/b", blob.SignOpts{Method: http.MethodGet, TTL: time.Minute})
		s.Close()
		if err != nil {
			t.Fatalf("SignedURL: %v", err)
		}
		want := strings.TrimSuffix(base, "/") + "/a%2Fb?"
		if !strings.HasPrefix(sg.URL, want) {
			t.Fatalf("base %q: URL %q, want prefix %q", base, sg.URL, want)
		}
	}
}

func TestNewErrors(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	badKey := t.TempDir()
	if err := os.WriteFile(filepath.Join(badKey, "sign.key"), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		cfg  localfs.Config
	}{
		{"root is a file", localfs.Config{Root: file}},
		{"base with query", localfs.Config{Root: t.TempDir(), BaseURL: "/blob?x=1"}},
		{"relative base", localfs.Config{Root: t.TempDir(), BaseURL: "blob"}},
		{"corrupt sign.key", localfs.Config{Root: badKey}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := localfs.New(tt.cfg)
			if err == nil {
				s.Close()
				t.Fatal("New succeeded")
			}
		})
	}
}
