package app_test

import (
	"context"

	activitydata "github.com/mochyai/mochy/internal/activity/data"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
	"testing"
	"time"
)

func refOf(in workapp.AttemptInput) workapp.ItemRef { return workapp.RefID(in.ItemID) }

func itemOf(t *testing.T, d fx, in workapp.AttemptInput) workdomain.ItemSnapshot {
	t.Helper()
	it, _, err := d.Work.Get(ctx, refOf(in))
	if err != nil {
		t.Fatal(err)
	}
	return it.Snapshot()
}

// The run end's Tx ends the run's work item and lets its writer key go:
// a crash right after it leaves nothing to reclaim, and the branch's key
// is free for the next run.
func TestRunEndEndsItsItem(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		if err := d.Stores.EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		if st := itemOf(t, d, in).State; st != workdomain.Succeeded {
			t.Fatalf("item %v after the run end, want Succeeded", st)
		}
		crash(t, d, in)
		_, done := d.DB.Process().Hold(ctx, in.Lease.Key)
		defer done()
		err := d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			l, err := d.DB.Leases().Acquire(tx, in.Lease.Key)
			if err != nil {
				return err
			}
			return d.DB.Leases().Release(tx, l)
		})
		if err != nil {
			t.Fatalf("taking the branch's writer key after the run end: %v", err)
		}
	})
}

// The give-up Terminal hook, under host's hook chain (execution's Abandon
// runs first and leaves the run's root to it), ends the run failed in the
// Tx that moves the item to Dead: the open calls are closed, the failure
// written, the list sees the end and the model pins are released.
func TestGiveUpTerminalEndsRun(t *testing.T) {
	t.Parallel()
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		d := newDepsWired(t, db)
		w, in := claimed(t, d, "1", time.Minute)
		round(t, d, &w)
		s, _ := kinds(runapp.KindAttempt)
		st, err := d.Work.End(ctx, in.No, in.Lease, workdomain.Outcome{Kind: workdomain.OutcomeFailed}, time.Now(), s)
		if err != nil || st != workdomain.Dead {
			t.Fatalf("End = %v, %v; want Dead", st, err)
		}
		status, o := runStatus(t, d, w.Ref.Run)
		if status != runapp.StatusEnded || o.Status != execdomain.Failed || o.FailureKind != runevent.FailureInternal {
			t.Fatalf("run %s %+v, want failed", status, o)
		}
		if n := len(entries(t, d, w.Branch, w.Expected)); n != 3 {
			t.Fatalf("%d closing entries, want two interrupted results and failure", n)
		}
		if v := listed(t, d, w.Branch); v.ActiveRun != nil || v.LatestRun == nil || v.LatestRun.Status != actdomain.RunFailed {
			t.Fatalf("list: active %+v, latest %+v; want the failed end", v.ActiveRun, v.LatestRun)
		}
	})
}

// A delegated child whose attempt goes Dead ends through the same give-up,
// so the parent parked on it is woken.
func TestGiveUpTerminalWakesParent(t *testing.T) {
	t.Parallel()
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		r := newRig(t, newDepsWired(t, db))
		w := answered(t, r.fx, "1")
		park := delegationPark(t, w.Ref.Run, "c1")
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
		if res := r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease}); res.Kind != runapp.ResultWait {
			t.Fatalf("park result = %+v", res)
		}
		child := kernel.RunOf(park.Outcome.Delegations[0].Exec)
		gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
		in := claim(t, r.fx, child, time.Minute)
		s, _ := kinds(runapp.KindAttempt)
		st, err := r.Work.End(ctx, in.No, in.Lease, workdomain.Outcome{Kind: workdomain.OutcomeFailed}, time.Now(), s)
		if err != nil || st != workdomain.Dead {
			t.Fatalf("End = %v, %v; want Dead", st, err)
		}
		if _, o := runStatus(t, r.fx, child); o == nil || o.Status != execdomain.Failed {
			t.Fatalf("child %+v, want failed", o)
		}
		if after := attemptItem(t, r.fx, w.Ref.Run).WaitGen; after <= gen {
			t.Fatalf("parent WaitGen %d -> %d, want woken", gen, after)
		}
	})
}

// listed is b's entry in the owner's list.
func listed(t *testing.T, d fx, b kernel.BranchID) actdomain.ListItem {
	t.Helper()
	snap, err := activitydata.New(d.DB).All(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, tv := range snap.Trees {
		for _, it := range tv.Items {
			if it.Branch == b {
				return it
			}
		}
	}
	t.Fatalf("branch %s not listed", b)
	return actdomain.ListItem{}
}

func TestWaker(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		rs := adopted(t, d, &w, 1)
		before := itemOf(t, d, in).WaitGen
		if err := runapp.Wake(d.Stores, ctx, rootExec(t, d, w)); err != nil {
			t.Fatal(err)
		}
		if after := itemOf(t, d, in).WaitGen; after != before+1 {
			t.Fatalf("WaitGen %d -> %d, want one wake", before, after)
		}
		if err := runapp.Wake(d.Stores, ctx, rs[0].Exec); err != nil {
			t.Fatalf("Wake of an exec with no item = %v", err)
		}
		if after := itemOf(t, d, in).WaitGen; after != before+1 {
			t.Fatalf("waking a tool exec moved the run item to %d", after)
		}
	})
}
