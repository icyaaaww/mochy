package blobtest

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

func putOpts(b []byte, contentType string) blob.SignOpts {
	return blob.SignOpts{
		Method: http.MethodPut, TTL: 5 * time.Minute,
		ContentType: contentType, Size: int64(len(b)), SHA256: digest(b),
	}
}

func signPut(t *testing.T, s Subject, key string, opts blob.SignOpts) blob.Signed {
	t.Helper()
	sg, err := s.Store.SignedURL(context.Background(), key, opts)
	if err != nil {
		t.Fatalf("SignedURL PUT %q: %v", key, err)
	}
	return sg
}

func testSignedPut(t *testing.T, s Subject) {
	b := payload(4<<10, 30)
	other := payload(len(b), 31)

	t.Run("upload", func(t *testing.T) {
		before := time.Now()
		sg := signPut(t, s, "sp/ok", putOpts(b, "image/png"))
		wantExpiry(t, sg, before, 5*time.Minute)
		if sg.Method != http.MethodPut {
			t.Fatalf("Signed.Method %q, want PUT", sg.Method)
		}
		if r := send(t, s, sg.Method, sg.URL, sg, b, nil); !r.ok() {
			t.Fatalf("signed PUT status %d: %s", r.status, r.body)
		}
		wantContent(t, s.Store, "sp/ok", b, "image/png")
		if r := send(t, s, sg.Method, sg.URL, sg, other, nil); r.ok() {
			t.Fatal("replayed signed PUT overwrote the object")
		}
		wantContent(t, s.Store, "sp/ok", b, "image/png")
	})
	t.Run("empty object", func(t *testing.T) {
		sg := signPut(t, s, "sp/empty", putOpts(nil, "text/plain"))
		if r := send(t, s, sg.Method, sg.URL, sg, nil, nil); !r.ok() {
			t.Fatalf("signed PUT of 0 bytes status %d: %s", r.status, r.body)
		}
		wantContent(t, s.Store, "sp/empty", nil, "text/plain")
	})
	t.Run("mismatch rejected", func(t *testing.T) {
		rejects := []struct {
			name   string
			body   []byte
			mutate func(*http.Request)
		}{
			{"body hash", other, nil},
			{"body longer", append(append([]byte(nil), b...), 'x'), nil},
			{"body shorter", b[:len(b)-1], nil},
			{"content type", b, func(r *http.Request) { r.Header.Set("Content-Type", "text/html") }},
		}
		for _, rj := range rejects {
			key := "sp/bad/" + rj.name
			sg := signPut(t, s, key, putOpts(b, "image/png"))
			if r := send(t, s, sg.Method, sg.URL, sg, rj.body, rj.mutate); r.ok() {
				t.Fatalf("%s: signed PUT accepted", rj.name)
			}
			wantAbsent(t, s.Store, key)
		}
	})
	t.Run("signed header missing", func(t *testing.T) {
		sg := signPut(t, s, "sp/hdr", putOpts(b, "image/png"))
		if len(sg.Headers) == 0 {
			t.Fatal("signed PUT carries no headers; Size, ContentType and SHA256 must be bound")
		}
		for h := range sg.Headers {
			r := send(t, s, sg.Method, sg.URL, sg, b, func(r *http.Request) { r.Header.Del(h) })
			if r.ok() {
				t.Fatalf("signed PUT without %s accepted", h)
			}
			wantAbsent(t, s.Store, "sp/hdr")
		}
	})
	t.Run("tampered rejected", func(t *testing.T) {
		sg := signPut(t, s, "sp/tamper", putOpts(b, "image/png"))
		for _, u := range tampered(t, sg.URL) {
			if r := send(t, s, sg.Method, u, sg, b, nil); r.ok() {
				t.Fatalf("tampered URL %s accepted", u)
			}
		}
		wantAbsent(t, s.Store, "sp/tamper")
		if got := list(t, s.Store, "sp/tamper"); len(got) != 0 {
			t.Fatalf("tampered PUT created %v", got)
		}
	})
	t.Run("existing key kept", func(t *testing.T) {
		if !s.NotApplicable.Has(t, "CreateOnly", s.CreateOnly) {
			return
		}
		mustPut(t, s.Store, "sp/exists", b, "image/png")
		sg, err := s.Store.SignedURL(context.Background(), "sp/exists", putOpts(other, "image/png"))
		if err == nil {
			if r := send(t, s, sg.Method, sg.URL, sg, other, nil); r.ok() {
				t.Fatal("signed PUT overwrote an existing key")
			}
		}
		wantContent(t, s.Store, "sp/exists", b, "image/png")
	})
	t.Run("wrong method rejected", func(t *testing.T) {
		sg := signPut(t, s, "sp/method", putOpts(b, "image/png"))
		if r := send(t, s, http.MethodGet, sg.URL, sg, nil, nil); r.ok() {
			t.Fatal("GET through a PUT URL accepted")
		}
	})
	t.Run("limits", func(t *testing.T) {
		long := putOpts(b, "image/png")
		long.TTL = blob.MaxPutTTL + time.Second
		big := putOpts(b, "image/png")
		big.Size = blob.MaxPutSize + 1
		for name, o := range map[string]blob.SignOpts{"ttl over 15 minutes": long, "size over 5GiB": big} {
			if _, err := s.Store.SignedURL(context.Background(), "sp/limit", o); err == nil {
				t.Fatalf("%s: signed", name)
			}
		}
	})
}

func testUnmeasuredPut(t *testing.T, s Subject) {
	body := payload(4096, 81)
	key := blob.StagingKey("file")
	sg := signPut(t, s, key, blob.SignOpts{Method: http.MethodPut, TTL: time.Minute, ContentType: "image/png", Unmeasured: true})
	if r := send(t, s, sg.Method, sg.URL, sg, body, func(r *http.Request) { r.Header.Set("Content-Type", "text/html") }); r.ok() {
		t.Fatal("changed content type accepted")
	}
	for h := range sg.Headers {
		if h != "Content-Type" {
			t.Fatalf("legacy client cannot send header %s", h)
		}
	}
	if r := send(t, s, sg.Method, sg.URL, sg, body, nil); !r.ok() {
		t.Fatalf("unmeasured PUT: %d %s", r.status, r.body)
	}
	rc, info, err := s.Store.Get(t.Context(), key, blob.Whole)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil || !bytes.Equal(got, body) || info.Size != int64(len(body)) || info.ContentType != "image/png" {
		t.Fatalf("GET = %d bytes, %+v, %v", len(got), info, err)
	}
	if info.SHA256 != (blob.SHA256{}) && info.SHA256 != digest(body) {
		t.Fatal("incorrect measured digest")
	}
}

func testUnmeasuredPutEmptyType(t *testing.T, s Subject) {
	key := blob.StagingKey("no-type")
	sg := signPut(t, s, key, blob.SignOpts{Method: http.MethodPut, TTL: time.Minute, Unmeasured: true})
	if r := send(t, s, sg.Method, sg.URL, sg, []byte("body"), nil); !r.ok() {
		t.Fatalf("empty type PUT: %d %s", r.status, r.body)
	}
}
