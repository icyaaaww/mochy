package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/testkit"
)

type result struct {
	data string
	end  *domain.Outcome
	err  error
}

// invokeAsync runs Invoke in a goroutine and returns its result channel.
func invokeAsync(s *app.Service, req app.InvokeRequest) <-chan result {
	out := make(chan result, 1)
	go func() {
		d, e, err := collect(s.Invoke(context.Background(), req))
		out <- result{d, e, err}
	}()
	return out
}

// waitSent waits until c has recorded n calls.
func waitSent(t *testing.T, c *conn, n int) {
	t.Helper()
	testkit.Eventually(t, "calls sent", testkit.Patience, func() bool {
		calls, _, _, _ := c.snapshot()
		return len(calls) >= n
	})
}

// waitAcks waits until c has recorded n acks; more fail the caller's check.
func waitAcks(t *testing.T, c *conn, n int) {
	t.Helper()
	testkit.Eventually(t, "acks sent", testkit.Patience, func() bool {
		_, _, acks, _ := c.snapshot()
		return len(acks) >= n
	})
}

// waitClosed waits until c is closed and returns the reason. Whoever drops
// the holder's entry closes the connection right after, and that may be
// the holder's own KeepHolding rather than the caller.
func waitClosed(t *testing.T, c *conn) app.CloseReason {
	t.Helper()
	var closed app.CloseReason
	testkit.Eventually(t, "connection closed", testkit.Patience, func() bool {
		_, _, _, closed = c.snapshot()
		return closed != 0
	})
	return closed
}

func execReq(id domain.CallID, m kernel.MachineID) app.InvokeRequest {
	return app.InvokeRequest{Owner: "alice", Machine: m, CallID: id, Op: domain.Op{Kind: "exec.run"}, Deadline: t0.Add(time.Minute)}
}

// A takeover moves the epoch: the old holder can no longer store frames,
// and a frame stamped with an epoch older than the dispatch is dropped. c3
// is queued by pc, so its body goes through the log: no reader waits for
// it in the holder.
func TestOldEpochRejected(t *testing.T) { onEngines(t, testOldEpochRejected) }

func testOldEpochRejected(t *testing.T, w *world) {
	a, b, c := w.process("pa"), w.process("pb"), w.process("pc")
	id := w.local(a)
	connA, connB := &conn{}, &conn{}
	e := w.connect(a, id, connA)
	if e != 1 {
		t.Fatalf("epoch %d", e)
	}
	w.hold(a, id, e)
	r3 := invokeAsync(c, execReq("c3", id))
	waitSent(t, connA, 1)

	if e := w.connect(b, id, connB); e != 2 {
		t.Fatalf("steal epoch %d", e)
	}
	err := a.ReceiveFrame(context.Background(), connA, frame(id, 1, "c3", 1, "x", nil))
	if !errors.Is(err, app.ErrLeaseLost) {
		t.Fatalf("old holder stored a frame: %v", err)
	}
	if _, _, acks, _ := connA.snapshot(); len(acks) != 0 {
		t.Fatalf("old holder acked %+v", acks)
	}
	if err := a.OnMachineHint(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	if closed := waitClosed(t, connA); closed != app.CloseSuperseded {
		t.Fatalf("old connection closed with %v", closed)
	}

	r4 := invokeAsync(b, execReq("c4", id))
	waitSent(t, connB, 1)
	if err := b.ReceiveFrame(context.Background(), connB, frame(id, 1, "c4", 1, "x", nil)); err != nil {
		t.Fatal(err)
	}
	if _, _, acks, _ := connB.snapshot(); len(acks) != 1 || !acks[0].Drop {
		t.Fatalf("stale frame acks %+v", acks)
	}

	// The daemon resends c3's result to the new holder: epoch 2 >= 1 is kept.
	for _, f := range []domain.Frame{frame(id, 2, "c3", 1, "y", nil), frame(id, 2, "c3", 2, "", completed()), frame(id, 2, "c4", 1, "", completed())} {
		if err := b.ReceiveFrame(context.Background(), connB, f); err != nil {
			t.Fatal(err)
		}
	}
	if r := <-r3; r.err != nil || r.data != "y" || *r.end != domain.Completed() {
		t.Fatalf("c3 %+v", r)
	}
	if r := <-r4; r.err != nil || *r.end != domain.Completed() {
		t.Fatalf("c4 %+v", r)
	}
}

func TestDisconnectOfOldEpochIsNoop(t *testing.T) { onEngines(t, testDisconnectOfOldEpochIsNoop) }

func testDisconnectOfOldEpochIsNoop(t *testing.T, w *world) {
	a, b := w.process("pa"), w.process("pb")
	id := w.local(a)
	w.connect(a, id, &conn{})
	w.connect(b, id, &conn{})
	if err := a.Disconnect(context.Background(), id, 1); err != nil {
		t.Fatal(err)
	}
	st, err := b.GetStatus(context.Background(), "alice", id)
	if err != nil || st.Presence != domain.PresenceOnline {
		t.Fatalf("status %+v %v", st, err)
	}
}
