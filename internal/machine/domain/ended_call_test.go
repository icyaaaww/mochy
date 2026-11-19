package domain

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// An ended call is final: whichever of a late report, a settle, a cancel or
// a caller-lost abort comes next, the outcome and the end time stay those of
// the first end. The store's version check decides a race between two ends;
// this is the rule behind it, for an end that is read back already ended.
func TestEndedCallIsFinal(t *testing.T) {
	c, m := dispatchedCall(t, "exec.run", RouteRemote)
	if _, err := c.Report(m.ID(), 5, Completed(), t0); err != nil {
		t.Fatal(err)
	}
	want := c.Snapshot()
	if want.State != CallEndedState || want.Outcome != Completed() {
		t.Fatalf("after the report: %+v", want)
	}
	later := t0.Add(2 * time.Minute) // past the call's deadline too

	if _, err := c.Report(m.ID(), 5, Failed(FailureOp), later); !errors.Is(err, ErrCallClosed) {
		t.Fatalf("second report: %v, want ErrCallClosed", err)
	}
	for name, hv := range map[string]HolderView{
		"offline":   {Machine: m.ID(), State: StateOffline},
		"revoked":   {Machine: m.ID(), State: StateRevoked},
		"connected": connectedView(m, 5),
	} {
		if ev, ok := c.Settle(hv, later); ok || ev != (CallEnded{}) {
			t.Fatalf("settle of an ended call with the machine %s: %+v %v", name, ev, ok)
		}
	}
	if ev, ok := c.AbortCallerLost(later); ok || ev != (CallEnded{}) {
		t.Fatalf("caller-lost abort of an ended call: %+v %v", ev, ok)
	}
	if _, send := c.Cancel(later); send {
		t.Fatal("a cancel of an ended call asks for a cancel frame")
	}
	if got := c.Snapshot(); !reflect.DeepEqual(got, want) {
		t.Fatalf("an ended call changed:\n got %+v\nwant %+v", got, want)
	}
}
