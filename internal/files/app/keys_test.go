package app_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
)

// A presigned attachment commits the first time its key is used; until
// its bytes are uploaded it is refused, and another owner never may use it.
func TestKeysCommitOnFirstUse(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		k := f.keys(false)
		d := declOf("png")
		p, err := k.Presign(f.ctx, user.Owner, d)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := k.Allowed(f.ctx, user.Owner, p.Key); err != nil || ok {
			t.Fatalf("Allowed before the PUT = %v, %v; want refused", ok, err)
		}
		if err := f.put(p.Key, []byte("png"), putOpts(d)); err != nil {
			t.Fatal(err)
		}
		if ok, err := k.Allowed(f.ctx, other.Owner, p.Key); err != nil || ok {
			t.Fatalf("Allowed(other) = %v, %v; want refused", ok, err)
		}
		if ok, err := k.Allowed(f.ctx, user.Owner, p.Key); err != nil || !ok {
			t.Fatalf("Allowed after the PUT = %v, %v", ok, err)
		}
		if data, mime, err := k.Read(f.ctx, user.Owner, p.Key); err != nil || string(data) != "png" || mime != "text/plain" {
			t.Fatalf("Read = %q %q %v", data, mime, err)
		}
	})
}

// Every refusal is ErrForbiddenKey; the same bytes, or the same idemKey,
// of one owner are one key; HistoryBytes inlines only when upstreams
// cannot fetch signed URLs.
func TestKeysRefuseAndDedupe(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		k := f.keys(false)
		k1, err := k.PutImage(f.ctx, user.Owner, "image/png", strings.NewReader("img"))
		if err != nil {
			t.Fatal(err)
		}
		if k2, err := k.PutImage(f.ctx, user.Owner, "image/png", strings.NewReader("img")); err != nil || k2 != k1 {
			t.Fatalf("PutImage again = %q, %v; want %q", k2, err, k1)
		}
		a1, err := k.Put(f.ctx, user.Owner, "run/0", "image/webp", strings.NewReader("w"))
		if err != nil || a1 == k1 {
			t.Fatalf("Put = %q, %v", a1, err)
		}
		if a2, err := k.Put(f.ctx, user.Owner, "run/0", "image/webp", strings.NewReader("w")); err != nil || a2 != a1 {
			t.Fatalf("Put again = %q, %v; want %q", a2, err, a1)
		}
		if _, _, err := k.Read(f.ctx, other.Owner, k1); !errors.Is(err, domain.ErrForbiddenKey) {
			t.Fatalf("another owner's Read = %v, want ErrForbiddenKey", err)
		}
		if _, err := k.SignedURL(f.ctx, other.Owner, k1, 0); !errors.Is(err, domain.ErrForbiddenKey) {
			t.Fatalf("another owner's SignedURL = %v, want ErrForbiddenKey", err)
		}
		if b, err := k.HistoryBytes(f.ctx, user.Owner, k1); err != nil || string(b) != "img" {
			t.Fatalf("HistoryBytes on a private store = %q, %v", b, err)
		}
		if b, err := f.keys(true).HistoryBytes(f.ctx, user.Owner, k1); err != nil || b != nil {
			t.Fatalf("HistoryBytes on public URLs = %q, %v; want nil", b, err)
		}
		rc, m, err := k.Open(f.ctx, user.Owner, k1)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != "img" || m.MediaType != "image/png" || m.Size != 3 {
			t.Fatalf("Open = %q %+v", b, m)
		}
	})
}

// An attachment larger than the attachment limit is refused unread.
func TestKeysPutBound(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		limit := f.lim.MaxSize(domain.UseAttachment)
		_, err := f.keys(false).PutImage(f.ctx, user.Owner, "image/png", strings.NewReader(strings.Repeat("x", int(limit)+1)))
		if !errors.Is(err, domain.ErrTooLarge) {
			t.Fatalf("PutImage over the limit = %v, want ErrTooLarge", err)
		}
	})
}

func TestKeysOpenNamedAndOwnedKeys(t *testing.T) {
	for _, c := range []struct {
		dir, name string
	}{
		{"files", "report.txt"},
		{"docs", "report.txt"},
		{"images/uploaded", "report.txt"},
		{"images/uploaded", "dot.png"},
		{"", strings.Repeat("a", 81) + ".txt"},
	} {
		t.Run(c.dir+"/"+c.name, func(t *testing.T) {
			runStore(t, func(t *testing.T, f *fx) {
				k := f.keys(false)
				m, err := k.Upload(f.ctx, app.UploadRequest{
					Actor: user, Kind: app.UploadFile, Dir: c.dir, Filename: c.name, MediaType: "text/plain", Data: []byte("hello"),
				})
				if err != nil {
					t.Fatal(err)
				}
				rc, got, err := k.Open(f.ctx, user.Owner, m.Key)
				if err != nil {
					t.Fatalf("Open(%q): %v", m.Key, err)
				}
				b, rerr := io.ReadAll(rc)
				rc.Close()
				if rerr != nil || string(b) != "hello" || got.ID != m.ID || got.Name != domain.SanitizeFilename(c.name) {
					t.Fatalf("Open(%q) = %q %+v (err %v), want hello %+v", m.Key, b, got, rerr, m)
				}
				if _, _, err := k.Open(f.ctx, other.Owner, m.Key); !errors.Is(err, domain.ErrNotFound) {
					t.Fatalf("foreign Open(%q) = %v, want ErrNotFound", m.Key, err)
				}
			})
		})
	}

	// Owned keys without an attachment row resolve cloud-space entries first
	// and fall back to legacy unrecorded blobs under the owner's prefix.
	t.Run("owned keys fall back to entries and legacy blobs", func(t *testing.T) {
		runStore(t, func(t *testing.T, f *fx) {
			k := f.keys(false)
			f.mustWrite(user, "docs/space.txt", "space-body", "")
			rc, m, err := k.Open(f.ctx, user.Owner, "u/u1/docs/space.txt")
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(rc)
			rc.Close()
			if string(b) != "space-body" || m.Size != 10 {
				t.Fatalf("space key Open = %q %+v", b, m)
			}

			const legacyKey = "u/u1/legacy/raw.txt"
			if _, err := f.blobs.Put(context.Background(), legacyKey, strings.NewReader("raw"),
				blob.PutOpts{ContentType: "text/plain", Size: 3, SHA256: sha256.Sum256([]byte("raw"))}); err != nil {
				t.Fatal(err)
			}
			rc, m, err = k.Open(f.ctx, user.Owner, legacyKey)
			if err != nil {
				t.Fatal(err)
			}
			b, _ = io.ReadAll(rc)
			rc.Close()
			if string(b) != "raw" || m.MediaType != "text/plain" || m.Size != 3 {
				t.Fatalf("legacy key Open = %q %+v", b, m)
			}
		})
	})
}
