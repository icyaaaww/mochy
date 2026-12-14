package stream

import (
	"bytes"
	"context"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// The wire contract keeps idle connections alive after their run metadata.
func TestCompatStreamKeepaliveAndHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := httptest.NewRecorder()
		done := make(chan struct{})
		finish := make(chan struct{})
		follow := func(context.Context, kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
			return func(yield func(execapp.FollowItem, error) bool) {
				<-finish
				yield(execapp.FollowItem{Chunk: &domain.Chunk{Seq: 1, Kind: domain.ChunkSeal, Outcome: completed}}, nil)
			}
		}
		go func() { defer close(done); Serve(rec, httptest.NewRequest("GET", "/", nil), started, Fresh(), follow) }()
		synctest.Wait()
		time.Sleep(30 * time.Second)
		synctest.Wait()
		close(finish)
		<-done
		for key, want := range map[string]string{"Content-Type": "text/event-stream", "Cache-Control": "no-cache", "Connection": "keep-alive", "X-Accel-Buffering": "no"} {
			if got := rec.Header().Get(key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
		frames := strings.Split(strings.TrimSpace(rec.Body.String()), "\n\n")
		if !strings.Contains(frames[0], `"type":"RUN_STARTED"`) {
			t.Fatalf("first frame %q", frames[0])
		}
		count := 0
		for _, frame := range frames {
			if strings.HasPrefix(frame, ":") {
				if frame != ": keepalive" {
					t.Errorf("keepalive frame = %q", frame)
				}
				count++
			}
		}
		if count != 15 {
			t.Fatalf("keepalives = %d, want 15 in 30s", count)
		}
		fs := parse(t, rec.Body.String())
		if len(fs) != 2 || fs[1].typ() != "RUN_FINISHED" {
			t.Fatalf("data frames %s", types(fs))
		}
	})
}

// frameWriter models the response-controller operations a real socket supports.
type frameWriter struct {
	header            http.Header
	body              bytes.Buffer
	deadline          time.Time
	left              []time.Duration // how far past its write each frame's deadline was set
	calls             []string
	fail              string
	frames, failAfter int
	blocked, release  chan struct{}
}

func (w *frameWriter) failing() bool { return w.frames >= w.failAfter }

func (w *frameWriter) Header() http.Header { return w.header }
func (*frameWriter) WriteHeader(int)       {}
func (w *frameWriter) SetWriteDeadline(d time.Time) error {
	w.frames++
	w.calls = append(w.calls, "deadline")
	w.deadline = d
	w.left = append(w.left, time.Until(d))
	if w.failing() && w.fail == "deadline" {
		return context.DeadlineExceeded
	}
	return nil
}
func (w *frameWriter) Write(b []byte) (int, error) {
	w.calls = append(w.calls, "write")
	if w.blocked != nil {
		close(w.blocked)
		<-w.release
	}
	if w.failing() && (w.fail == "write" || w.fail == "timeout") {
		if w.fail == "timeout" {
			time.Sleep(time.Until(w.deadline))
		}
		return 0, context.DeadlineExceeded
	}
	return w.body.Write(b)
}
func (w *frameWriter) FlushError() error {
	w.calls = append(w.calls, "flush")
	if w.failing() && w.fail == "flush" {
		return context.DeadlineExceeded
	}
	return nil
}

func TestFrameDeadlineAndFailures(t *testing.T) {
	for _, fail := range []string{"", "deadline", "write", "flush", "timeout"} {
		t.Run(fail, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				// The stream's first frame fails; the flush that opens it does not.
				w := &frameWriter{header: make(http.Header), fail: fail, failAfter: 2}
				s := newSSE(t.Context(), w)
				start := time.Now()
				err := s.event(7, runevent.NewTextMessageContent("m", "x"))
				if (err != nil) != (fail != "") || err != nil && !errors.Is(err, httpkit.ErrWrite) {
					t.Fatalf("write = %v", err)
				}
				if !w.deadline.Equal(start.Add(10 * time.Second)) {
					t.Fatalf("deadline %v, want %v", w.deadline, start.Add(10*time.Second))
				}
				want := "deadline,flush,deadline,write,flush"
				if fail == "deadline" {
					want = "deadline,flush,deadline"
				}
				if fail == "write" || fail == "timeout" {
					want = "deadline,flush,deadline,write"
				}
				if got := strings.Join(w.calls, ","); got != want {
					t.Fatalf("operations %q, want %q", got, want)
				}
			})
		})
	}
}

// A stream stays open for as long as its run, so each frame, a keepalive
// included, gets a deadline a full WriteTimeout past its own write, not one
// fixed when the stream opened.
func TestEveryFrameGetsItsOwnDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &frameWriter{header: make(http.Header)}
		s := newSSE(t.Context(), w)
		stop := s.Keepalive(httpkit.Keepalive)
		if err := s.event(1, runevent.NewTextMessageContent("m", "x")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3*httpkit.Keepalive + time.Second)
		synctest.Wait()
		stop()
		if len(w.left) != 5 {
			t.Fatalf("frames written = %d, want the opening flush, the event and three keepalives", len(w.left))
		}
		for i, left := range w.left {
			if left != httpkit.WriteTimeout {
				t.Errorf("frame %d: deadline %v past its write, want %v", i, left, httpkit.WriteTimeout)
			}
		}
	})
}

func TestServeReturnsAfterFrameFailure(t *testing.T) {
	for _, fail := range []string{"write", "flush", "timeout"} {
		t.Run(fail, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := &frameWriter{header: make(http.Header), fail: fail, failAfter: 3}
				if fail == "timeout" {
					w.failAfter = 1
				}
				f := &follower{l: priming(t).seal(completed)}
				Serve(w, httptest.NewRequest("GET", "/", nil), started, Fresh(), f.follow)
				writes := len(w.calls)
				time.Sleep(3 * httpkit.Keepalive)
				synctest.Wait()
				if len(w.calls) != writes {
					t.Fatal("writer used after Serve returned")
				}
			})
		})
	}
}

func TestKeepaliveStopWaitsForInflightWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &frameWriter{header: make(http.Header), blocked: make(chan struct{}), release: make(chan struct{})}
		s := newSSE(t.Context(), w)
		stop := s.Keepalive(httpkit.Keepalive)
		<-w.blocked
		stopped := make(chan struct{})
		go func() { stop(); close(stopped) }()
		synctest.Wait()
		select {
		case <-stopped:
			t.Fatal("stop returned while write was in flight")
		default:
		}
		close(w.release)
		<-stopped
		before := w.body.String()
		time.Sleep(3 * httpkit.Keepalive)
		synctest.Wait()
		if got := w.body.String(); got != before || got != ": keepalive\n\n" {
			t.Fatalf("writes after stop: %q", got)
		}
	})
}

func TestConcurrentFramesNeverInterleave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &frameWriter{header: make(http.Header)}
		s := newSSE(t.Context(), w)
		stop := s.Keepalive(httpkit.Keepalive)
		var wg sync.WaitGroup
		for i := range 100 {
			wg.Go(func() {
				time.Sleep(httpkit.Keepalive)
				if err := s.event(int64(i), runevent.NewTextMessageContent("m", strings.Repeat("x", 1024))); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		synctest.Wait()
		stop()
		fs := parse(t, w.body.String())
		if len(fs) != 100 || strings.Count(w.body.String(), ": keepalive\n\n") != 1 {
			t.Fatalf("frames = %d", len(fs))
		}
		ids := make(map[int64]bool)
		for _, f := range fs {
			if ids[f.id] {
				t.Fatalf("duplicate id %d", f.id)
			}
			ids[f.id] = true
		}
	})
}

func TestKeepaliveFailureEndsBeforeNextDataFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &frameWriter{header: make(http.Header), fail: "write", failAfter: 3}
		f := &follower{l: priming(t).seal(completed)}
		follow := func(ctx context.Context, cur kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
			return func(yield func(execapp.FollowItem, error) bool) {
				time.Sleep(3 * httpkit.Keepalive)
				for item, err := range f.follow(ctx, cur) {
					if !yield(item, err) {
						return
					}
				}
			}
		}
		Serve(w, httptest.NewRequest("GET", "/", nil), started, Fresh(), follow)
		// The failed keepalive ends the stream: the data frame after it
		// fails without touching the connection.
		if w.frames != 3 {
			t.Fatalf("frame attempts = %d, want the opening flush, started and the failed keepalive", w.frames)
		}
		fs := parse(t, w.body.String())
		if len(fs) != 1 || fs[0].typ() != "RUN_STARTED" {
			t.Fatalf("frames = %s", types(fs))
		}
		before := len(w.calls)
		time.Sleep(3 * httpkit.Keepalive)
		synctest.Wait()
		if len(w.calls) != before {
			t.Fatal("keepalive survived Serve")
		}
	})
}

// A client that stalls while the run is idle ends the stream: the failed
// keepalive ends Serve without waiting for the run's next chunk.
func TestKeepaliveFailureEndsIdleStream(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := &frameWriter{header: make(http.Header), fail: "write", failAfter: 2}
		idle := func(ctx context.Context, _ kernel.Cursor) iter.Seq2[execapp.FollowItem, error] {
			return func(yield func(execapp.FollowItem, error) bool) {
				<-ctx.Done()
				yield(execapp.FollowItem{}, ctx.Err())
			}
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			Serve(w, httptest.NewRequest("GET", "/", nil), started, Fresh(), idle)
		}()
		select {
		case <-done:
		case <-time.After(3 * httpkit.Keepalive):
			t.Fatal("the stream outlived a failed keepalive")
		}
	})
}
