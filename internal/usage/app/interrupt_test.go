package app

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/domain"
)

func TestMarkInterruptedOnlyOpenOfAttempt(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.mustBegin(t, beginIn("q1"))
	e.mustBegin(t, beginIn("q2"))
	e.mustBegin(t, beginIn("q3"))
	if err := e.finish.Do(ctx, finishIn("q3", reported, nil)); err != nil {
		t.Fatal(err)
	}
	next := kernel.LeaseRef{Key: lease.Key, Gen: lease.Gen + 1}
	e.fence[lease.Key] = next.Gen
	in := beginIn("q4")
	in.Lease = next
	e.mustBegin(t, in)

	applies := e.db.applies
	if err := e.hook(ctx, lease); err != nil {
		t.Fatal(err)
	}
	want := map[domain.RequestID]domain.Status{
		"q1": domain.StatusInterrupted, "q2": domain.StatusInterrupted,
		"q3": domain.StatusCompleted, "q4": domain.StatusOpen,
	}
	for id, st := range want {
		if got := e.snap(t, id).Status; got != st {
			t.Errorf("%s: status %s, want %s", id, got, st)
		}
	}
	if e.db.applies != applies+1 {
		t.Errorf("applies %d, want one more than %d", e.db.applies, applies)
	}
	self, _ := e.db.Run(ctx, "o1", "r1", domain.ScopeSelf)
	if self.Counts != (domain.Counts{Open: 1, Interrupted: 2, Completed: 1}) {
		t.Errorf("self counts = %+v", self.Counts)
	}

	applies = e.db.applies
	if err := e.hook(ctx, lease); err != nil || e.db.applies != applies {
		t.Errorf("repeat hook = %v, applies %d->%d", err, applies, e.db.applies)
	}
}

// A late Finish commits between the hook's read and its Save: the hook
// rereads, finds a terminal record and leaves it.
func TestMarkInterruptedRacesFinish(t *testing.T) {
	ctx := context.Background()
	e := newEnv()
	e.mustBegin(t, beginIn("q1"))
	e.db.beforeSave = func(db *fakeDB) {
		if err := NewFinish(db, db.bind, e.clock).Do(ctx, finishIn("q1", reported, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.hook(ctx, lease); err != nil {
		t.Fatal(err)
	}
	if s := e.snap(t, "q1"); s.Status != domain.StatusCompleted || s.Late {
		t.Errorf("record = %+v", s)
	}
	self, _ := e.db.Run(ctx, "o1", "r1", domain.ScopeSelf)
	if self.Counts != (domain.Counts{Completed: 1}) {
		t.Errorf("self counts = %+v", self.Counts)
	}
}
