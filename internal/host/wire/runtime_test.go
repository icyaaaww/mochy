package wire

import (
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

// workerFake records the worker calls in order.
type workerFake struct {
	mu    sync.Mutex
	log   *[]string
	grace time.Duration
}

func (w *workerFake) add(s string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	*w.log = append(*w.log, s)
}

func (w *workerFake) Start(context.Context) { w.add("work start") }
func (w *workerFake) Drain(_ context.Context, grace time.Duration) int {
	w.grace = grace
	w.add("work drain")
	return 0
}

func TestRuntimeLifecycle(t *testing.T) {
	t.Parallel()
	var log []string
	w := &workerFake{log: &log}
	step := func(name string) func(context.Context) error {
		return func(context.Context) error { w.add(name); return nil }
	}
	h := http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusTeapot) })
	rt := NewRuntime("127.0.0.1:0", h, w, step("resolve owner"), step("register machine"))
	if err := rt.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	resp, err := testClient.Get("http://" + rt.Addr() + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	select {
	case <-rt.DrainSignal():
		t.Fatal("drain signal closed before Drain")
	default:
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range 2 {
		if err := rt.Drain(ctx); err != nil {
			t.Fatal(err)
		}
	}
	<-rt.DrainSignal()
	if w.grace <= 0 || w.grace > 5*time.Second {
		t.Fatalf("grace = %v", w.grace)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if c, err := net.DialTimeout("tcp", rt.Addr(), time.Second); err == nil {
		c.Close()
		t.Fatal("listener still accepts after Close")
	}
	want := []string{"resolve owner", "register machine", "work start", "work drain", "work drain"}
	if !slices.Equal(log, want) {
		t.Fatalf("order = %v, want %v", log, want)
	}
}

func TestRuntimeStepFailureStopsStart(t *testing.T) {
	t.Parallel()
	var log []string
	w := &workerFake{log: &log}
	rt := NewRuntime("127.0.0.1:0", http.NotFoundHandler(), w,
		func(context.Context) error { return errBoom },
		func(context.Context) error { t.Fatal("ran past a failed step"); return nil })
	if err := rt.Start(t.Context()); !errors.Is(err, errBoom) {
		t.Fatalf("Start = %v", err)
	}
	if rt.Addr() != "" || len(log) != 0 {
		t.Fatalf("listened or started work: %q %v", rt.Addr(), log)
	}
	if err := rt.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
}
