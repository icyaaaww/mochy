package app_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/domain"
)

// The sweep deletes an ended call and its body once both its end and its
// deadline are CallRetention behind, never earlier: an answered call whose
// consumer may still read the body stays until then, and a call the sweep
// settles only now starts its retention now.
func TestSweepPurgesEndedCallsAfterRetention(t *testing.T) {
	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	c := &conn{}
	e := w.connect(a, id, c)
	far := execReq("c-far", id)
	far.Deadline = t0.Add(3 * domain.CallRetention)
	results := []<-chan result{invokeAsync(a, execReq("c-done", id)), invokeAsync(a, far)}
	waitSent(t, c, 2)
	for _, call := range []domain.CallID{"c-done", "c-far"} {
		if err := a.ReceiveFrame(context.Background(), c, frame(id, e, call, 1, "out", completed())); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range results {
		if got := <-r; got.err != nil || got.data != "out" {
			t.Fatalf("call %+v", got)
		}
	}
	if err := a.Disconnect(context.Background(), id, e); err != nil {
		t.Fatal(err)
	}
	late := execReq("c-late", id)
	late.Deadline = t0.Add(time.Second)
	lateRes := invokeAsync(a, late)
	w.queued("c-late")

	sweep := func(at time.Time) {
		t.Helper()
		w.clock.Set(at)
		if err := a.Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	kept := func(want ...domain.CallID) {
		t.Helper()
		for _, call := range []domain.CallID{"c-done", "c-far", "c-late"} {
			_, _, err := lockedReader{w.store}.GetCall(context.Background(), call)
			has := err == nil
			if wanted := slices.Contains(want, call); has != wanted {
				t.Fatalf("call %s kept %v, want %v (err %v)", call, has, wanted, err)
			}
			body, _ := lockedReader{w.store}.ReadBody(context.Background(), call, 0, 10)
			if !has && len(body) != 0 {
				t.Fatalf("call %s deleted with %d body chunks left", call, len(body))
			}
		}
	}
	retention := domain.CallRetention
	sweep(t0.Add(time.Minute + retention - time.Second))
	kept("c-done", "c-far", "c-late")
	if got := <-lateRes; got.err != nil || got.end == nil || got.end.Kind == domain.OutcomeCompleted {
		t.Fatalf("late call %+v, want settled by the sweep", got)
	}
	sweep(t0.Add(time.Minute + retention))
	kept("c-far", "c-late")
	sweep(t0.Add(time.Minute + 2*retention - time.Second))
	kept("c-far")
	sweep(t0.Add(4*retention - time.Second))
	kept("c-far")
	sweep(t0.Add(4 * retention))
	kept()
}
