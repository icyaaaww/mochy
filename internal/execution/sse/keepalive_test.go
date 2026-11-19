package sse_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/execution/sse"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

const keepaliveFrame = ": keepalive\n\n"

// recorder is a ResponseWriter that keeps every Write as one frame, the
// write deadlines it was given, and can start failing writes.
type recorder struct {
	mu        sync.Mutex
	header    http.Header
	frames    []string
	deadlines []time.Duration
	failed    bool
}

func newRecorder() *recorder { return &recorder{header: http.Header{}} }

func (r *recorder) Header() http.Header { return r.header }
func (r *recorder) WriteHeader(int)     {}
func (r *recorder) Flush()              {}

func (r *recorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failed {
		return 0, errors.New("client gone")
	}
	r.frames = append(r.frames, string(b))
	return len(b), nil
}

func (r *recorder) SetWriteDeadline(t time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deadlines = append(r.deadlines, time.Until(t))
	return nil
}

func (r *recorder) fail() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed = true
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.frames)
}

func keepalives(frames []string) int {
	n := 0
	for _, f := range frames {
		if f == keepaliveFrame {
			n++
		}
	}
	return n
}

// handle runs the events route for f into w with ctx as the request's.
func handle(ctx context.Context, f sse.Follower, w http.ResponseWriter) {
	mux := http.NewServeMux()
	sse.Register(mux, f)
	req := httptest.NewRequestWithContext(ctx, "GET", "/v1/executions/t1/events", nil)
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "o1"}))
	mux.ServeHTTP(w, req)
}

// idleRun serves a stream that shows one chunk, stays quiet for idle, then
// shows another and seals.
func idleRun(t *testing.T, idle time.Duration) *recorder {
	t.Helper()
	s := newStream()
	s.add(genStart(1, 1), text(1, 1, "a"))
	w := newRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		handle(t.Context(), s, w)
	}()
	time.Sleep(idle)
	s.add(text(1, 1, "b"), seal(1, 1, domain.Outcome{Status: domain.Completed}))
	<-done
	return w
}

// One chunk then 30s of quiet: a keepalive every 2s, the first only after
// the first frame, and the events themselves unchanged.
func TestRunStreamKeepsAliveWhileQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := idleRun(t, 30*time.Second).snapshot()
		if n := keepalives(frames); n < 14 || n > 15 {
			t.Fatalf("keepalives = %d, want 14-15 over 30s idle", n)
		}
		first := slices.Index(frames, keepaliveFrame)
		if first < 1 || !strings.Contains(strings.Join(frames[:first], ""), `"name":"protocol"`) {
			t.Fatalf("keepalive before the first frame: %q", frames)
		}
		if last := frames[len(frames)-1]; !strings.Contains(last, "RUN_FINISHED") {
			t.Fatalf("last frame %q, want RUN_FINISHED", last)
		}
	})
}

// Keepalives are SSE comments: the ids and payloads of the events read the
// same as without them.
func TestRunStreamKeepaliveLeavesEventIDsIntact(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var events []string
		for _, f := range idleRun(t, 5*time.Second).snapshot() {
			if f != keepaliveFrame {
				events = append(events, strings.SplitN(f, "\n", 2)[0])
			}
		}
		want := []string{`data: {"type":"CUSTOM","name":"protocol","value":{"version":2}}`,
			"id: 1.1", "id: 1.2", "id: 1.3", "id: 1.4"}
		if !slices.Equal(events, want) {
			t.Fatalf("event heads %q, want %q", events, want)
		}
	})
}

// Nothing writes to the response once the handler has returned.
func TestRunStreamKeepaliveStopsWithHandler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := idleRun(t, 3*time.Second)
		before := len(w.snapshot())
		time.Sleep(time.Minute)
		synctest.Wait()
		if after := len(w.snapshot()); after != before {
			t.Fatalf("wrote %d frames after the handler returned", after-before)
		}
	})
}

// A client that went away ends the stream at the next keepalive, without
// a panic: the stream is not lost, the reader is gone.
func TestRunStreamKeepaliveEndsOnWriteFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newStream()
		s.add(genStart(1, 1))
		w := newRecorder()
		done := make(chan struct{})
		go func() {
			defer close(done)
			handle(t.Context(), s, w)
		}()
		synctest.Wait()
		w.fail()
		time.Sleep(10 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("handler still running after its writes failed")
		}
		if n := keepalives(w.snapshot()); n != 0 {
			t.Fatalf("keepalives = %d recorded after the client went away", n)
		}
	})
}

func TestEveryFrameHasWriteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := idleRun(t, 3*time.Second)
		frames := w.snapshot()
		if len(w.deadlines) != len(frames) {
			t.Fatalf("%d deadlines for %d frames", len(w.deadlines), len(frames))
		}
		for i, d := range w.deadlines {
			if d != sse.WriteTimeout {
				t.Fatalf("deadline %d = %v, want %v", i, d, sse.WriteTimeout)
			}
		}
	})
}
