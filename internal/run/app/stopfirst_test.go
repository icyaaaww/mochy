package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// A user's stop halts the run held here while its record is still being
// written; the run's stopped end waits for that record, which decides it:
// the queued turn is withdrawn once (old
// TestStopHaltsGenerationWhileItsRecordIsWritten, 0d5092b; code:chat#73).
func TestStopHaltsTheRunHereWhileItsRecordIsWritten(t *testing.T) {
	t.Parallel()
	var waits storetest.LockWaits
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		a := newDepsAs(t, db, nil)
		w, in := claimed(t, a, "1", time.Minute)
		open(t, a, w)
		running(t, a, w, false)
		watched, release := a.Exec.Watch(ctx, kernel.ExecOf(w.Ref.Run), owner)
		defer release()

		recorded, stopped := make(chan struct{}), make(chan error, 1)
		unblock := sync.OnceFunc(func() { close(recorded) })
		defer unblock()
		go func() {
			stopped <- a.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				_, err := a.Exec.CancelIn(ctx, a.Exec.Unit(tx), execapp.CancelCmd{Owner: owner, ID: kernel.ExecOf(w.Ref.Run), Reason: execdomain.UserStop})
				<-recorded
				return err
			})
		}()
		select {
		case <-watched.Done():
		case <-time.After(10 * time.Second):
			unblock()
			t.Fatal("the run here kept going while its stop was being recorded")
		}

		p := endPlan(t, a, w.Ref.Run, in.Lease, rundomain.Stopped())
		ended := make(chan error, 1)
		go func() { ended <- a.Stores.EndRun(waits.Watch(t.Context()), p) }()
		waits.Await(t, 1)
		unblock()
		if err := <-stopped; err != nil {
			t.Fatalf("stop: %v", err)
		}
		if err := <-ended; err != nil {
			t.Fatalf("end: %v", err)
		}
		withdrawnOnce(t, a, w)
		if k := pendingKinds(t, a, w.Branch); len(k) != 0 {
			t.Fatalf("pending %v, want the queued turn withdrawn", k)
		}
	}, matrix.Wrap(waits.Wrap))
}
