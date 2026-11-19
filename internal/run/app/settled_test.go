package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"

	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// wakeQueued reports whether the run.wake item of j exists, and checks its
// payload when it does.
func wakeQueued(t *testing.T, d fx, j runapp.WakeJob) bool {
	t.Helper()
	it, _, err := d.Work.Get(ctx, workapp.RefKey(runapp.KindWake, workdomain.DedupeKey(j.DedupeKey())))
	if errors.Is(err, workapp.ErrNotFound) {
		return false
	}
	if it.State().Terminal() {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	if got, err := runapp.DecodeWake(it.Payload()); err != nil || got != j {
		t.Fatalf("payload %+v, %v, want %+v", got, err, j)
	}
	return true
}

// clearWake voids j's run.wake item when one is queued, so a test sees
// only what its own Tx enqueues.
func clearWake(t *testing.T, d fx, j runapp.WakeJob) {
	t.Helper()
	err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return d.Stores.Work.VoidTx(ctx, tx, workapp.RefKey(runapp.KindWake, workdomain.DedupeKey(j.DedupeKey())))
	})
	if err != nil && !errors.Is(err, workapp.ErrNotFound) {
		t.Fatal(err)
	}
}

// The run end Tx enqueues its branch's run.wake: items may still
// wait there. A rolled-back end enqueues nothing.
func TestRunEndWakesTheBranch(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		job := runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: w.Branch}
		clearWake(t, d, job)
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		boom := errors.New("boom")
		err := d.Loop().InTx(ctx, func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
			if err := d.Stores.EndRunIn(ctx, tx, p); err != nil {
				return err
			}
			return boom
		})
		if !errors.Is(err, boom) {
			t.Fatal(err)
		}
		if wakeQueued(t, d, job) {
			t.Fatal("a rolled-back run end left a run.wake")
		}
		if err := d.Stores.EndRun(ctx, endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())); err != nil {
			t.Fatal(err)
		}
		if !wakeQueued(t, d, job) {
			t.Fatal("no run.wake after the run end")
		}
	})
}
