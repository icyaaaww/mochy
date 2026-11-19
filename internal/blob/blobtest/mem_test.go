package blobtest

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
)

// settable is a test clock for Mem.Now.
type settable struct {
	mu sync.Mutex
	t  time.Time
}

func (c *settable) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }

func (c *settable) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

func memSignPut(t *testing.T, m *Mem, key string, b []byte, ttl time.Duration) blob.Signed {
	t.Helper()
	d := declare(b, "text/plain")
	sg, err := m.SignedURL(context.Background(), key, blob.SignOpts{Method: http.MethodPut, TTL: ttl,
		ContentType: d.ContentType, Size: d.Size, SHA256: d.SHA256})
	if err != nil {
		t.Fatalf("SignedURL: %v", err)
	}
	return sg
}

func TestMemSignsByItsClock(t *testing.T) {
	clock := &settable{t: t0}
	m := NewMem(t)
	m.Now = clock.now
	body := []byte("hello")
	sg := memSignPut(t, m, "a/b", body, 10*time.Minute)
	if want := t0.Add(10 * time.Minute); !sg.ExpiresAt.Equal(want) {
		t.Fatalf("ExpiresAt %v, want the clock plus the TTL %v", sg.ExpiresAt, want)
	}
	clock.set(t0.Add(10*time.Minute + time.Second))
	if err := m.PutSigned(sg, body); err == nil {
		t.Fatal("PUT after the clock passed the expiry was accepted")
	}
	wantAbsent(t, m, "a/b")
	clock.set(t0.Add(10 * time.Minute))
	if err := m.PutSigned(sg, body); err != nil {
		t.Fatalf("PUT at the expiry: %v", err)
	}
	wantContent(t, m, "a/b", body, "text/plain")
}

func TestMemPutSigned(t *testing.T) {
	body := []byte("the bytes the URL binds")
	t.Run("stores the bound bytes", func(t *testing.T) {
		m := NewMem(t)
		if err := m.PutSigned(memSignPut(t, m, "k", body, time.Minute), body); err != nil {
			t.Fatal(err)
		}
		wantContent(t, m, "k", body, "text/plain")
	})
	t.Run("existing key", func(t *testing.T) {
		m := NewMem(t)
		mustPut(t, m, "k", body, "text/plain")
		err := m.PutSigned(memSignPut(t, m, "k", body, time.Minute), body)
		if !errors.Is(err, blob.ErrExists) {
			t.Fatalf("PutSigned over an existing key = %v, want ErrExists", err)
		}
	})
	t.Run("other bytes", func(t *testing.T) {
		m := NewMem(t)
		other := []byte("other bytes of the same length!")[:len(body)]
		if err := m.PutSigned(memSignPut(t, m, "k", body, time.Minute), other); err == nil {
			t.Fatal("PUT of bytes the URL did not bind was accepted")
		}
		wantAbsent(t, m, "k")
	})
	t.Run("other content type", func(t *testing.T) {
		m := NewMem(t)
		sg := memSignPut(t, m, "k", body, time.Minute)
		sg.Headers.Set("Content-Type", "image/png")
		if err := m.PutSigned(sg, body); err == nil {
			t.Fatal("PUT with a content type the URL did not bind was accepted")
		}
		wantAbsent(t, m, "k")
	})
}
