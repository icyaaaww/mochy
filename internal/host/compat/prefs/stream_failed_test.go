package prefs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/mochyai/mochy/internal/kernel"
)

// serve runs one stream request as owner until it ends or the test ends.
func serve(t *testing.T, f *fake, owner kernel.OwnerID) (w *recorder, done <-chan struct{}) {
	t.Helper()
	w = &recorder{header: http.Header{}}
	ended := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	go func() {
		defer close(ended)
		router(f.deps(true)).ServeHTTP(w, as(httptest.NewRequest(http.MethodGet, "/v1/preferences/events", nil).WithContext(ctx), owner))
	}()
	return w, ended
}

func (f *fake) failWith(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

// A hint whose re-read failed has no second hint coming, so the stream
// ends and the client reconnects: the new stream starts from a snapshot that
// holds the change the hint announced.
func TestStreamEndsWhenItsRereadFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		w, done := serve(t, f, "alice")
		synctest.Wait()
		if len(w.snapshot()) != 1 {
			t.Fatalf("want the snapshot frame, got %q", w.snapshot())
		}

		if rec := put(t, router(f.deps(true)), "alice", `{"memory_enabled":true}`); rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d", rec.Code)
		}
		f.failWith(errors.New("db down"))
		f.hint("alice")
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("stream outlived its failed re-read")
		}
		if len(w.snapshot()) != 1 {
			t.Fatalf("frames after the failed re-read: %q", w.snapshot())
		}

		f.failWith(nil)
		again, _ := serve(t, f, "alice")
		synctest.Wait()
		if frames := again.snapshot(); len(frames) != 1 || !strings.Contains(frames[0], `"memory_enabled":true`) {
			t.Fatalf("reconnect snapshot %q, want the change", frames)
		}
	})
}
