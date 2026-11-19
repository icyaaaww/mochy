package app_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/testkit"
)

// reconnect connects id again on s with the calls the daemon still has,
// then reconciles as the entry does.
func (w *world) reconnect(s *app.Service, id kernel.MachineID, c *conn, open ...domain.CallID) domain.Epoch {
	w.t.Helper()
	ctx := context.Background()
	e, err := s.Connect(ctx, c, domain.TransportInproc, domain.Nonce{},
		domain.HelloFrame{Machine: id, Version: v1, Capabilities: allCaps, Open: open}, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := s.Reconcile(ctx, id, e, open); err != nil {
		w.t.Fatal(err)
	}
	if err := s.DispatchQueued(ctx, id); err != nil {
		w.t.Fatal(err)
	}
	return e
}

// startCall invokes op on id in the background and waits until c got it.
func startCall(t *testing.T, s *app.Service, c *conn, id kernel.MachineID, call domain.CallID, ctx context.Context) chan error {
	t.Helper()
	req := app.InvokeRequest{Owner: "alice", Machine: id, CallID: call, Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Hour)}
	res := make(chan error, 1)
	go func() {
		_, _, err := collect(s.Invoke(ctx, req))
		res <- err
	}()
	waitSent(t, c, 1)
	return res
}

// Port of TestRPC_CancelWhileOfflineIsForwardedOnResume: a call cancelled
// while its daemon is away gets its cancel frame once the daemon is back
// and says it still runs it.
func TestCancelWhileOfflineIsForwardedOnReconnect(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	ctx, cancel := context.WithCancel(context.Background())
	res := startCall(t, a, c, id, "c1", ctx)
	if err := a.Disconnect(context.Background(), id, e); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	testkit.Eventually(t, "the cancel recorded", testkit.Patience, func() bool { return w.call("c1").State() == domain.CallCancelRequestedState })
	if _, cancels, _, _ := c.snapshot(); len(cancels) != 0 {
		t.Fatalf("cancel sent on the dropped connection: %v", cancels)
	}
	c2 := &conn{}
	w.reconnect(a, id, c2, "c1")
	if _, cancels, _, _ := c2.snapshot(); !slices.Equal(cancels, []domain.CallID{"c1"}) {
		t.Fatalf("cancels after reconnect %v, want c1", cancels)
	}
}

// A call the reconnecting daemon no longer has (it restarted) ends Lost at
// once instead of at its deadline; one it still has but the server ended
// is dropped on it.
func TestReconcileEndsForgottenAndDropsEnded(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	res := startCall(t, a, c, id, "c1", context.Background())
	if err := a.Disconnect(context.Background(), id, e); err != nil {
		t.Fatal(err)
	}
	c2 := &conn{}
	w.reconnect(a, id, c2, "gone")
	if got := w.call("c1"); got.State() != domain.CallEndedState || got.Outcome().Kind != domain.OutcomeLost {
		t.Fatalf("forgotten call %v %+v, want Lost", got.State(), got.Outcome())
	}
	if err := <-res; err != nil {
		t.Fatalf("invoke of the forgotten call: %v", err)
	}
	if _, _, acks, _ := c2.snapshot(); !slices.Equal(acks, []ack{{ID: "gone", Drop: true}}) {
		t.Fatalf("acks %+v, want the unknown call dropped", acks)
	}
}

// A deferred order waits for the machine while it is offline, past Grace,
// and is sent at its next connection, once.
func TestDeferredOrderWaitsForReconnect(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	if err := a.Disconnect(context.Background(), id, e); err != nil {
		t.Fatal(err)
	}
	op := domain.Op{Kind: "process.release", Payload: []byte(`{}`)}
	for range 2 { // deferring again changes nothing
		if err := a.Defer(context.Background(), "alice", id, "rel1", op); err != nil {
			t.Fatal(err)
		}
	}
	w.clock.Set(t0.Add(2 * grace))
	if err := a.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st := w.call("rel1").State(); st != domain.CallQueuedState {
		t.Fatalf("deferred order %v after Grace, want still queued", st)
	}
	c2 := &conn{}
	w.reconnect(a, id, c2)
	if calls, _, _, _ := c2.snapshot(); len(calls) != 1 || calls[0].ID != "rel1" || calls[0].Op.Kind != op.Kind {
		t.Fatalf("calls after reconnect %+v", calls)
	}
	if err := a.Defer(context.Background(), "bob", id, "rel2", op); !errors.Is(err, domain.ErrNotOwner) {
		t.Fatalf("another owner's defer: %v", err)
	}
}

// A dispatched deferred order whose daemon reconnects without it is sent
// again rather than lost: it may never have arrived.
func TestDeferredOrderIsResentWhenForgotten(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	if err := a.Defer(context.Background(), "alice", id, "rel1", domain.Op{Kind: "process.release"}); err != nil {
		t.Fatal(err)
	}
	waitSent(t, c, 1)
	if err := a.Disconnect(context.Background(), id, e); err != nil {
		t.Fatal(err)
	}
	c2 := &conn{}
	w.reconnect(a, id, c2)
	if calls, _, _, _ := c2.snapshot(); len(calls) != 1 || calls[0].ID != "rel1" {
		t.Fatalf("resent %+v", calls)
	}
}

// Right after a start, a call to a machine whose daemon has not dialed
// back yet waits for it, within the startup window; after the window it
// fails offline at once.
func TestStartupWaitForReconnect(t *testing.T) {
	ctx := context.Background()
	startupWait := func(cfg *app.Config) { cfg.StartupWait = 30 * time.Second }
	offline := func(t *testing.T) (*world, kernel.MachineID) {
		w := newWorld(t)
		id := w.local(w.process("pa")) // registered, never connected: offline
		return w, id
	}
	t.Run("waits for the reconnect", func(t *testing.T) {
		w, id := offline(t)
		b := w.service("pb", startupWait)
		c := &conn{}
		res := make(chan error, 1)
		go func() {
			_, _, err := collect(b.Invoke(ctx, app.InvokeRequest{Owner: "alice", Machine: id, CallID: "c1",
				Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Minute)}))
			res <- err
		}()
		waitTimer(t, w.clock)
		select {
		case err := <-res:
			t.Fatalf("returned before the reconnect: %v", err)
		default:
		}
		w.connect(b, id, c)
		waitSent(t, c, 1)
		if err := b.ReceiveFrame(ctx, c, frame(id, 1, "c1", 1, "", completed())); err != nil {
			t.Fatal(err)
		}
		if err := <-res; err != nil {
			t.Fatal(err)
		}
	})
	t.Run("queries do not wait", func(t *testing.T) {
		w, id := offline(t)
		b := w.service("pb", startupWait)
		st, err := b.GetStatus(ctx, "alice", id)
		if err != nil || st.Presence != domain.PresenceOffline {
			t.Fatalf("status %+v %v", st, err)
		}
	})
	t.Run("after the window", func(t *testing.T) {
		w, id := offline(t)
		b := w.service("pb", startupWait)
		w.clock.Set(t0.Add(31 * time.Second))
		_, _, err := collect(b.Invoke(ctx, app.InvokeRequest{Owner: "alice", Machine: id, CallID: "c1",
			Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Hour)}))
		if !errors.Is(err, domain.ErrMachineOffline) {
			t.Fatalf("err = %v, want offline at once", err)
		}
	})
	t.Run("cancel ends the wait", func(t *testing.T) {
		w, id := offline(t)
		b := w.service("pb", startupWait)
		cctx, cancel := context.WithCancel(ctx)
		res := make(chan error, 1)
		go func() {
			_, _, err := collect(b.Invoke(cctx, app.InvokeRequest{Owner: "alice", Machine: id, CallID: "c1",
				Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Minute)}))
			res <- err
		}()
		cancel()
		select {
		case err := <-res:
			if err == nil {
				t.Fatal("a cancelled wait succeeded")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cancel did not end the wait")
		}
	})
	t.Run("ends at the window", func(t *testing.T) {
		w, id := offline(t)
		b := w.service("pb", startupWait)
		res := make(chan error, 1)
		go func() {
			_, _, err := collect(b.Invoke(ctx, app.InvokeRequest{Owner: "alice", Machine: id, CallID: "c1",
				Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Hour)}))
			res <- err
		}()
		waitTimer(t, w.clock)
		w.clock.Set(t0.Add(31 * time.Second))
		select {
		case err := <-res:
			if !errors.Is(err, domain.ErrMachineOffline) {
				t.Fatalf("err = %v, want offline", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the wait outlived its window")
		}
	})
}

// §3.7 "the hint reaches the holder after it changed process": a call
// dispatched by pa, whose daemon moved to pb still running it, is
// cancelled from pc. The hint goes to the machine, so pb sends the cancel
// at once; addressed to pa, the dispatcher, it reached nobody holding the
// connection and the call ran on to its deadline.
func TestCancelReachesTheHolderAfterItMoved(t *testing.T) {
	onEngines(t, testCancelReachesTheHolderAfterItMoved)
}

func testCancelReachesTheHolderAfterItMoved(t *testing.T, w *world) {
	a, b, c := w.process("pa"), w.process("pb"), w.process("pc")
	id := w.local(a)
	connA := &conn{}
	w.connect(a, id, connA)
	res := startCall(t, a, connA, id, "cm1", context.Background())
	connB := &conn{cancelled: make(chan domain.CallID, 4)}
	w.hold(b, id, w.reconnect(b, id, connB, "cm1"))
	if err := c.CancelCall(context.Background(), "cm1"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-connB.cancelled:
		if got != "cm1" {
			t.Fatalf("cancel sent for %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the new holder never got the cancel")
	}
	end := domain.Cancelled(domain.CancelRequested)
	if err := b.ReceiveFrame(context.Background(), connB, frame(id, 2, "cm1", 1, "", &end)); err != nil {
		t.Fatal(err)
	}
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	if got := w.call("cm1").Outcome(); got != end {
		t.Fatalf("outcome %+v", got)
	}
}
