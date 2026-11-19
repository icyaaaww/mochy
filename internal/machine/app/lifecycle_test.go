package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

func TestGraceThenSweepFailsQueued(t *testing.T) {
	w := newWorld(t)
	a, b := w.process("pa"), w.process("pb")
	id := w.local(a)
	w.connect(a, id, &conn{})
	if err := a.Disconnect(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	st, _ := b.GetStatus(context.Background(), "alice", id)
	if st.Presence != domain.PresenceReconnecting {
		t.Fatalf("presence %v", st.Presence)
	}
	req := execReq("c7", id)
	req.Deadline = t0.Add(time.Hour)
	r := invokeAsync(b, req)
	w.queued("c7")
	w.clock.Set(t0.Add(grace))
	if err := b.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := <-r; got.err != nil || *got.end != domain.Failed(domain.FailureOffline) {
		t.Fatalf("queued call %+v", got)
	}
	st, _ = b.GetStatus(context.Background(), "alice", id)
	if st.Presence != domain.PresenceOffline {
		t.Fatalf("presence after sweep %v", st.Presence)
	}
}

// Ports TestStartupWait_AwaitStartupWaitsForReconnect: a call made while the
// daemon has not yet reconnected waits in Grace, and once it reconnects the
// call is dispatched and completes instead of failing.
func TestGraceCallCompletesAfterReconnect(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	w.connect(a, id, &conn{})
	if err := a.Disconnect(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	r := invokeAsync(a, execReq("c11", id))
	w.queued("c11")
	w.clock.Set(t0.Add(grace / 2))
	c := &conn{}
	e := w.connect(a, id, c)
	waitSent(t, c, 1)
	if err := a.ReceiveFrame(context.Background(), c, frame(id, e, "c11", 1, "ok", completed())); err != nil {
		t.Fatal(err)
	}
	if got := <-r; got.err != nil || *got.end != domain.Completed() || got.data != "ok" {
		t.Fatalf("call after reconnect %+v", got)
	}
}

func TestDeadlineTimesOut(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	w.connect(a, id, c)
	req := execReq("c8", id)
	req.Deadline = t0.Add(10 * time.Second)
	r := invokeAsync(a, req)
	waitSent(t, c, 1)
	if calls, _, _, _ := c.snapshot(); calls[0].Timeout != 10*time.Second {
		t.Fatalf("timeout %v", calls[0].Timeout)
	}
	w.clock.Set(t0.Add(10 * time.Second))
	if got := <-r; got.err != nil || *got.end != domain.TimedOut() {
		t.Fatalf("got %+v", got)
	}
}

func TestCancelDispatched(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	w.connect(a, id, c)
	r := invokeAsync(a, execReq("c9", id))
	waitSent(t, c, 1)
	if err := a.CancelCall(context.Background(), "c9"); err != nil {
		t.Fatal(err)
	}
	if _, cancels, _, _ := c.snapshot(); len(cancels) != 1 || w.call("c9").State() != domain.CallCancelRequestedState {
		t.Fatalf("cancels %v state %v", cancels, w.call("c9").State())
	}
	end := domain.Cancelled(domain.CancelRequested)
	if err := a.ReceiveFrame(context.Background(), c, frame(id, 1, "c9", 1, "", &end)); err != nil {
		t.Fatal(err)
	}
	if got := <-r; got.err != nil || *got.end != end {
		t.Fatalf("got %+v", got)
	}
}

// A relay whose caller lease is lost is aborted on its next stored batch,
// with no chunk written and a cancel sent to the daemon.
func TestCallerLostAbortsRelay(t *testing.T) { onEngines(t, testCallerLostAbortsRelay) }

func testCallerLostAbortsRelay(t *testing.T, w *world) {
	a, b := w.process("pa"), w.process("pb")
	id := w.local(a)
	c := &conn{}
	w.hold(a, id, w.connect(a, id, c))
	holdRelayCaller(w)
	r := invokeAsync(b, app.InvokeRequest{
		Owner: "alice", Machine: id, CallID: "c10", Op: domain.Op{Kind: "httprelay.request"},
		Caller: relayCaller, Deadline: t0.Add(time.Minute),
	})
	waitSent(t, c, 1)
	w.fenceCaller()
	if err := a.ReceiveFrame(context.Background(), c, frame(id, 1, "c10", 1, "tok", nil)); err != nil {
		t.Fatal(err)
	}
	if got := <-r; got.err != nil || *got.end != domain.Cancelled(domain.CancelCallerLost) {
		t.Fatalf("got %+v", got)
	}
	_, cancels, acks, _ := c.snapshot()
	if w.appends() != 0 || len(cancels) == 0 || cancels[0] != "c10" || len(acks) != 1 || !acks[0].Drop {
		t.Fatalf("appends %d cancels %v acks %+v", w.appends(), cancels, acks)
	}
}

// KeepHolding holds without renewing until a takeover, which the new
// holder's Connect hints on the machine topic; then it drops and closes the
// connection.
func TestKeepHoldingStopsOnTakeover(t *testing.T) { onEngines(t, testKeepHoldingStopsOnTakeover) }

func testKeepHoldingStopsOnTakeover(t *testing.T, w *world) {
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	done := make(chan error, 1)
	go func() { done <- a.KeepHolding(context.Background(), id, e) }()
	if _, _, ok := a.Connections().Get(id); !ok {
		t.Fatal("holder lost its entry")
	}
	w.connect(w.process("pb"), id, &conn{})
	if err := <-done; !errors.Is(err, app.ErrLeaseLost) {
		t.Fatalf("KeepHolding returned %v", err)
	}
	if _, _, ok := a.Connections().Get(id); ok {
		t.Fatal("superseded entry kept")
	}
	if _, _, _, closed := c.snapshot(); closed != app.CloseSuperseded {
		t.Fatalf("closed with %v", closed)
	}
}

// KeepHolding ends when the process stops itself: the Hold's ctx ends with
// store.ErrProcessStopped and the connection is closed with the reconnect
// code, so its daemon goes to another process instead of stopping.
func TestKeepHoldingStopsOnSelfStop(t *testing.T) {
	w := newWorld(t)
	life, stop := context.WithCancelCause(context.Background())
	a := w.service("pa", func(cfg *app.Config) { cfg.Holds = stoppable{life} })
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	done := make(chan error, 1)
	go func() { done <- a.KeepHolding(context.Background(), id, e) }()
	stop(errStopped)
	if err := <-done; !errors.Is(err, app.ErrLeaseLost) || !errors.Is(err, errStopped) {
		t.Fatalf("KeepHolding returned %v", err)
	}
	if _, _, _, closed := c.snapshot(); closed != app.CloseReconnect {
		t.Fatalf("closed with %v", closed)
	}
}

var errStopped = errors.New("process stopped")

// stoppable Holds on life, as store.Process Holds on its identity.
type stoppable struct{ life context.Context }

func (s stoppable) Hold(ctx context.Context, _ string) (context.Context, func()) {
	held, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(s.life, func() { cancel(context.Cause(s.life)) })
	return held, func() { stop(); cancel(context.Canceled) }
}

// A connected holder whose process died lapses into Grace at once, with no
// expiry to wait for; the sweep that sees it records the end, and Grace
// runs out grace after it.
func TestDeadHolderLapses(t *testing.T) {
	w := newWorld(t)
	a, b := w.process("pa"), w.process("pb")
	id := w.local(a)
	w.connect(a, id, &conn{})
	if st, _ := b.GetStatus(context.Background(), "alice", id); st.Presence != domain.PresenceOnline {
		t.Fatalf("presence while pa lives %v", st.Presence)
	}
	w.kill("pa")
	if err := b.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st, _ := b.GetStatus(context.Background(), "alice", id); st.Presence != domain.PresenceReconnecting || !st.GraceUntil.Equal(t0.Add(grace)) {
		t.Fatalf("presence after pa died %v until %v", st.Presence, st.GraceUntil)
	}
	w.clock.Set(t0.Add(grace))
	if err := b.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st, _ := b.GetStatus(context.Background(), "alice", id); st.Presence != domain.PresenceOffline {
		t.Fatalf("presence after grace %v", st.Presence)
	}
}
