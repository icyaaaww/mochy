package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// A frame that names another machine's call changes nothing: it is dropped
// and acked as dropped, in every state the call can be in. In particular a
// machine cannot end someone else's call by naming it once its caller lease
// is lost; that would cancel on the sender's connection and leave the
// command on the call's own machine running.
func TestForeignMachineFrameIsInert(t *testing.T) { onEngines(t, testForeignMachineFrameIsInert) }

func testForeignMachineFrameIsInert(t *testing.T, w *world) {
	ctx := context.Background()
	a, b := w.process("pa"), w.process("pb")
	owned := w.local(a)
	foreign, err := a.RegisterLocal(ctx, "bob", "install2", domain.Metadata{Hostname: "pc"})
	if err != nil {
		t.Fatal(err)
	}
	ownedConn, foreignConn := &conn{}, &conn{}
	ownedEpoch := w.connect(a, owned, ownedConn)
	w.hold(a, owned, ownedEpoch)
	foreignEpoch := w.connect(a, foreign, foreignConn)
	holdRelayCaller(w)
	r := invokeAsync(b, app.InvokeRequest{
		Owner: "alice", Machine: owned, CallID: "c-foreign", Op: domain.Op{Kind: "httprelay.request"},
		Caller: relayCaller, Deadline: t0.Add(time.Minute),
	})
	waitSent(t, ownedConn, 1)

	dropped := func(step string, f domain.Frame) {
		t.Helper()
		before := len(snapshotAcks(foreignConn))
		if err := a.ReceiveFrame(ctx, foreignConn, f); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		_, cancels, acks, closed := foreignConn.snapshot()
		if len(acks) != before+1 || !acks[before].Drop || len(cancels) != 0 || closed != 0 {
			t.Fatalf("%s: acks %+v, cancels %v, closed %v; want one more drop and nothing else", step, acks, cancels, closed)
		}
		if w.call("c-foreign").Ended() || w.appends() != 0 {
			t.Fatalf("%s: the call was touched (ended %v, %d appended)", step, w.call("c-foreign").Ended(), w.appends())
		}
	}
	end := domain.Completed()
	dropped("a chunk", frame(foreign, foreignEpoch, "c-foreign", 1, "stolen", nil))
	dropped("an end", frame(foreign, foreignEpoch, "c-foreign", 1, "", &end))
	w.fenceCaller()
	dropped("a chunk after the caller lease was lost", frame(foreign, foreignEpoch, "c-foreign", 1, "stolen", nil))

	// The call's own machine still finds the lost lease, and its daemon is
	// the one told to stop.
	if err := a.ReceiveFrame(ctx, ownedConn, frame(owned, ownedEpoch, "c-foreign", 1, "tok", nil)); err != nil {
		t.Fatal(err)
	}
	if got := <-r; got.err != nil || *got.end != domain.Cancelled(domain.CancelCallerLost) {
		t.Fatalf("got %+v", got)
	}
	if _, cancels, _, _ := ownedConn.snapshot(); len(cancels) != 1 || cancels[0] != "c-foreign" {
		t.Fatalf("cancels to the call's machine %v", cancels)
	}
}

func snapshotAcks(c *conn) []ack {
	_, _, acks, _ := c.snapshot()
	return acks
}
