package prefs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// recorder captures the frames a streaming handler writes.
type recorder struct {
	header http.Header
	mu     sync.Mutex
	frames []string
}

func (s *recorder) Header() http.Header { return s.header }
func (s *recorder) WriteHeader(int)     {}
func (s *recorder) Flush()              {}
func (s *recorder) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, string(p))
	return len(p), nil
}

func (s *recorder) snapshot() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.frames...)
}

// Row 55: frame 1 is the snapshot; a PUT gives frame 2; a duplicate hint
// and another owner's hint add none; an hour idle is only keepalives and
// reads nothing; disconnect ends the handler.
func TestStreamPushesChangesWithoutPolling(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		d := f.deps(true)
		h := router(d)
		ctx, disconnect := context.WithCancel(t.Context())
		defer disconnect()
		w := &recorder{header: http.Header{}}
		done := make(chan struct{})
		go func() {
			defer close(done)
			h.ServeHTTP(w, as(httptest.NewRequest(http.MethodGet, "/v1/preferences/events", nil).WithContext(ctx), "alice"))
		}()
		synctest.Wait()
		frames := w.snapshot()
		want := "event: preferences\ndata: {\"experience_improvement_enabled\":false,\"memory_enabled\":false,\"manual_channel_switch\":false}\n\n"
		if len(frames) != 1 || frames[0] != want || w.header.Get("Content-Type") != "text/event-stream" {
			t.Fatalf("want one snapshot frame, got %q", frames)
		}

		// A PUT stores the switch; its owner's hint drives one re-read and frame.
		if rec := put(t, h, "alice", `{"experience_improvement_enabled":true}`); rec.Code != http.StatusOK {
			t.Fatalf("PUT = %d", rec.Code)
		}
		f.hint("alice")
		synctest.Wait()
		frames = w.snapshot()
		if len(frames) != 2 || !strings.Contains(frames[1], `"experience_improvement_enabled":true`) {
			t.Fatalf("change not pushed: %q", frames)
		}
		f.hint("alice")
		f.hint("bob")
		synctest.Wait()
		if len(w.snapshot()) != 2 {
			t.Fatalf("unchanged preferences re-sent: %q", w.snapshot())
		}
		reads := f.readCount()

		time.Sleep(time.Hour)
		synctest.Wait()
		for _, frame := range w.snapshot()[2:] {
			if frame != ": keepalive\n\n" {
				t.Fatalf("unexpected frame while idle: %q", frame)
			}
		}
		if n := len(w.snapshot()) - 2; n != int(time.Hour/keepalive) {
			t.Fatalf("keepalives = %d, want %d", n, time.Hour/keepalive)
		}
		if f.readCount() != reads {
			t.Fatalf("stream polled the owners: %d reads, want %d", f.readCount(), reads)
		}

		disconnect()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("stream outlived its client")
		}
	})
}

// A lost hint transport ends the stream so the client reconnects for a
// fresh snapshot.
func TestStreamEndsWithItsWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newFake()
		w := &recorder{header: http.Header{}}
		done := make(chan struct{})
		go func() {
			defer close(done)
			router(f.deps(true)).ServeHTTP(w, as(httptest.NewRequest(http.MethodGet, "/v1/preferences/events", nil), "alice"))
		}()
		synctest.Wait()
		f.drop("alice")
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("stream outlived its watch")
		}
	})
}

func TestStreamUnavailableWithoutPubSub(t *testing.T) {
	f := newFake()
	rec := httptest.NewRecorder()
	router(f.deps(false)).ServeHTTP(rec, as(httptest.NewRequest(http.MethodGet, "/v1/preferences/events", nil), "alice"))
	if rec.Code != http.StatusServiceUnavailable || f.readCount() != 0 {
		t.Fatalf("got %d after %d reads", rec.Code, f.readCount())
	}
}

func TestStreamSnapshotFailureIsAnError(t *testing.T) {
	f := newFake()
	f.err = errors.New("db down")
	rec := httptest.NewRecorder()
	router(f.deps(true)).ServeHTTP(rec, as(httptest.NewRequest(http.MethodGet, "/v1/preferences/events", nil), "alice"))
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Content-Type") == "text/event-stream" {
		t.Fatalf("got %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}
