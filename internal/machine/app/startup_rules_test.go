package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/testkit"
)

func waitTimer(t *testing.T, c *clock) {
	t.Helper()
	testkit.Eventually(t, "timer registered", testkit.Patience, func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, timer := range c.timers {
			if !timer.done {
				return true
			}
		}
		return false
	})
}

func TestStartupWaitEndsAtEarlierDeadline(t *testing.T) {
	w := newWorld(t)
	a := w.service("a", func(cfg *app.Config) { cfg.StartupWait = 30 * time.Second })
	id := w.local(a)
	req := execReq("short-deadline", id)
	req.Deadline = t0.Add(5 * time.Second)
	done := invokeAsync(a, req)
	waitTimer(t, w.clock)
	w.clock.Set(req.Deadline)
	select {
	case result := <-done:
		if !errors.Is(result.err, domain.ErrMachineOffline) {
			t.Fatalf("deadline: %+v", result)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("startup wait outlived request deadline")
	}
}

// A call whose deadline is later than the startup window still stops
// waiting when the window closes, rather than holding the call until the
// deadline: the wait is the shorter of the two.
func TestStartupWaitEndsAtTheWindow(t *testing.T) {
	w := newWorld(t)
	a := w.service("a", func(cfg *app.Config) { cfg.StartupWait = 30 * time.Second })
	id := w.local(a) // registered, never connected
	req := execReq("window", id)
	req.Deadline = t0.Add(time.Hour)
	done := invokeAsync(a, req)
	waitTimer(t, w.clock)
	w.clock.Set(t0.Add(30 * time.Second))
	select {
	case result := <-done:
		if !errors.Is(result.err, domain.ErrMachineOffline) {
			t.Fatalf("window: %+v", result)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("startup wait outlived the window")
	}
}

func TestZeroGraceFailsOnDisconnect(t *testing.T) {
	w := newWorld(t)
	a := w.service("a", func(cfg *app.Config) { cfg.Grace = time.Nanosecond })
	id := w.local(a)
	c := &conn{}
	epoch := w.connect(a, id, c)
	if err := a.Disconnect(t.Context(), id, epoch); err != nil {
		t.Fatal(err)
	}
	w.clock.Set(t0.Add(time.Nanosecond))
	select {
	case got := <-invokeAsync(a, execReq("offline", id)):
		if !errors.Is(got.err, domain.ErrMachineOffline) {
			t.Fatalf("invoke: %v", got.err)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("a call to a machine whose grace is over waited for the daemon")
	}
	if _, _, err := w.reader().GetCall(t.Context(), "offline"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("offline call queued: %v", err)
	}
}

// Config.Grace zero is the default wait, not "fail at once": a deployment
// that wants no wait passes the smallest positive grace, as the test above
// does. A call made 30s after the daemon dropped is queued for it, and it
// fails offline only once the sweep finds the grace over.
func TestUnsetGraceWaitsForTheDaemon(t *testing.T) {
	w := newWorld(t)
	a := w.service("a", func(cfg *app.Config) { cfg.Grace = 0 })
	id := w.local(a)
	epoch := w.connect(a, id, &conn{})
	if err := a.Disconnect(t.Context(), id, epoch); err != nil {
		t.Fatal(err)
	}
	w.clock.Set(t0.Add(30 * time.Second))
	req := execReq("waits", id)
	req.Deadline = t0.Add(time.Hour)
	done := invokeAsync(a, req)
	w.queued("waits")
	if st, err := a.GetStatus(t.Context(), "alice", id); err != nil || st.Presence != domain.PresenceReconnecting {
		t.Fatalf("status %+v %v, want the daemon reconnecting", st, err)
	}
	w.clock.Set(t0.Add(10 * time.Minute))
	if err := a.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || *got.end != domain.Failed(domain.FailureOffline) {
			t.Fatalf("queued call %+v", got)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("the queued call was not settled once the grace was over")
	}
}

// A zero StartupWait means no wait: the first call to a machine that has not
// connected fails offline at once, though the clock never moves, and the
// service waits on no timer for it.
func TestZeroStartupWaitDoesNotWait(t *testing.T) {
	w := newWorld(t)
	a := w.service("a", func(cfg *app.Config) { cfg.StartupWait = 0 })
	id := w.local(a) // registered, never connected
	select {
	case got := <-invokeAsync(a, execReq("no-wait", id)):
		if !errors.Is(got.err, domain.ErrMachineOffline) {
			t.Fatalf("err = %v, want offline", got.err)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("a call waited for the daemon though StartupWait is zero")
	}
	w.clock.mu.Lock()
	defer w.clock.mu.Unlock()
	if len(w.clock.timers) != 0 {
		t.Fatalf("%d timers were registered", len(w.clock.timers))
	}
}

func TestReplacedConnectionKeepsPendingCalls(t *testing.T) {
	w := newWorld(t)
	a, b := w.process("old"), w.process("new")
	id := w.local(a)
	old := &conn{}
	w.connect(a, id, old)
	done := streamAsync(t, a, execReq("pending", id))
	waitSent(t, old, 1)
	if err := a.ReceiveFrame(t.Context(), old, frame(id, 1, "pending", 1, "first", nil)); err != nil {
		t.Fatal(err)
	}
	next := &conn{}
	epoch := w.reconnect(b, id, next, "pending")
	if err := a.OnMachineHint(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	for _, f := range []domain.Frame{frame(id, epoch, "pending", 1, "first", nil), frame(id, epoch, "pending", 2, "second", completed())} {
		if err := b.ReceiveFrame(t.Context(), next, f); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if text, _ := checkBody(t, got.chunks); text != "firstsecond" {
			t.Fatalf("body %q", text)
		}
	case <-time.After(testkit.Patience):
		t.Fatal("replaced call did not finish")
	}
}
