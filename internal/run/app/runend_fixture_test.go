package app_test

import (
	"context"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// claim acquires run's run.attempt item as work's claim does; the lease is
// the branch's WriterKey, Held for the test.
func claim(t *testing.T, d fx, run kernel.RunID, ttl time.Duration) workapp.AttemptInput {
	t.Helper()
	it, _, err := d.Work.Get(ctx, workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey(run)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := kinds(runapp.KindAttempt)
	in, err := acquireItem(t, d.DB, d.Work, it, time.Now(), s)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// claimed admits run id and claims its attempt; w writes at the head.
func claimed(t *testing.T, d fx, id string, ttl time.Duration) (loopapp.Write, workapp.AttemptInput) {
	t.Helper()
	p := admitNew(t, d, id)
	in := claim(t, d, p.Run.ID, ttl)
	return runWrite(t, d, p.Run.ID, in.Lease), in
}

// endPlan ends the stored run with o, as run's commitEnd plans it.
func endPlan(t *testing.T, d fx, run kernel.RunID, lease kernel.LeaseRef, o execdomain.Outcome) runapp.RunEndPlan {
	t.Helper()
	r, err := d.Runs.Get(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	return runapp.RunEndPlan{Run: r, Lease: lease, Outcome: o}
}

// runStatus is run's status as GetRun shows it, derived from its root,
// and, once ended, the root's outcome.
func runStatus(t *testing.T, d fx, run kernel.RunID) (runapp.RunStatus, *execdomain.Outcome) {
	t.Helper()
	r, err := d.Runs.Get(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Ended() {
		return runapp.StatusOf(r), nil
	}
	return runapp.StatusOf(r), &r.Outcome
}

// entries reads b's raw log after seq from.
func entries(t *testing.T, d fx, b kernel.BranchID, from kernel.Seq) []wire.Entry {
	t.Helper()
	var out []wire.Entry
	err := d.Loop().InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) error {
		v, err := runapp.ConvIn(d.Stores, l).Branches().WriteView(ctx, b)
		if err != nil || v.Head <= from {
			return err
		}
		raw, err := runapp.ConvIn(d.Stores, l).Branches().ReadRange(ctx, b, from+1, v.Head)
		for _, r := range raw {
			e, err := wire.Upcast(r)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// acquireItem claims it as work's claim loop does: Hold its FenceKey for
// the test, then Acquire.
func acquireItem(t *testing.T, db store.DB, w *workdata.Store, it workdomain.Item, now time.Time, s workdomain.KindSpec) (workapp.AttemptInput, error) {
	t.Helper()
	held, done := db.Process().Hold(ctx, it.FenceKey())
	t.Cleanup(done)
	return w.Acquire(held, it.ID(), now, s)
}

// crash leaves in's attempt to a process that has died, as when its holder
// crashed: the item's key and holder column name it, so the next claim
// takes the item over.
func crash(t *testing.T, d fx, in workapp.AttemptInput) {
	t.Helper()
	gone := storetest.Crash(t, d.DB, in.Lease.Key)
	err := d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE work_items SET holder = ? WHERE id = ?`, gone, string(in.ItemID))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
