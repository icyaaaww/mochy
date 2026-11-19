package app_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

var errRedo = errors.New("the stop's Tx is redone")

// A stop's Tx that has already stopped the background call here and is
// then rolled back (redone) does not make the call end failed: the killed
// call ends cancelled although its end read no stop record, and the redone
// stop, which finds it ended, changes nothing. The user's stop
// then notifies once.
func TestAwaitStoppedByARedoneStopEndsCancelled(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, exec, in := awaiting(t, d)
		entered, release := make(chan struct{}), make(chan struct{})
		done := runAwait(t, d, w, exec, in.Lease, killedOnStop(entered, release))
		<-entered
		err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			if _, err := d.Exec.CancelIn(ctx, d.Exec.Unit(tx), execapp.CancelCmd{Owner: owner, ID: exec, Reason: execdomain.UserStop}); err != nil {
				return err
			}
			return errRedo
		})
		if !errors.Is(err, errRedo) {
			t.Fatalf("first try = %v, want it rolled back", err)
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatalf("the call's end: %v", err)
		}
		if _, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: exec, Reason: execdomain.UserStop}); err != nil {
			t.Fatalf("redone stop: %v", err)
		}
		if e := execution(t, d, exec); e.Outcome().Status != execdomain.Cancelled {
			t.Fatalf("exec %s %+v, want cancelled", e.State(), e.Outcome())
		}
		if ns := notices(t, d, w.Branch); len(ns) != 1 {
			t.Fatalf("notices %+v, want 1", ns)
		}
	})
}

// A stop that stopped the background call here before its record is
// written holds the tree's root lock, and the call's end takes that lock
// before it reads the call: the end waits for the record, which decides
// it. Here the model's TaskStop record says the stop shows the result, so
// the end notifies nothing. The stop here is the unrecorded one
// (the store is down), then the record commits under the root lock it
// holds, as cancelOne does in one Tx. On SQLite the one writer already
// orders the two Tx; the race was PG's.
func TestAwaitEndWaitsForTheStopRecordUnderTheRootLock(t *testing.T) {
	t.Parallel()
	var waits storetest.LockWaits
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		var down atomic.Bool
		d := newDepsAs(t, downDB{DB: db, down: &down}, nil)
		w, exec, in := awaiting(t, d)
		entered, release := make(chan struct{}), make(chan struct{})
		ended := runAwaitIn(waits.Watch(t.Context()), t, d, w, exec, in.Lease, killedOnStop(entered, release))
		done := make(chan error, 1)
		go func() { done <- <-ended }()
		<-entered

		locked, record := make(chan struct{}), make(chan struct{})
		var once sync.Once
		recorded := make(chan error, 1)
		go func() {
			recorded <- db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				u := d.Exec.Unit(tx)
				if err := d.Exec.LockRoots(ctx, u, exec); err != nil {
					return err
				}
				once.Do(func() { close(locked) })
				<-record
				_, err := d.Exec.CancelIn(ctx, u, execapp.CancelCmd{Owner: owner, ID: exec, Reason: execdomain.ModelStop})
				return err
			})
		}()
		<-locked
		down.Store(true)
		if _, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: exec, Reason: execdomain.ModelStop}); !errors.Is(err, errDown) {
			t.Fatalf("unrecorded stop = %v, want the store's failure", err)
		}
		down.Store(false)
		close(release)
		// The call's end is blocked on the root lock the record holds, so it
		// cannot have ended.
		waits.Await(t, 1)
		select {
		case err := <-done:
			t.Fatalf("the call ended (%v) while its stop's record was still being written", err)
		default:
		}
		close(record)
		if err := <-recorded; err != nil {
			t.Fatalf("stop record: %v", err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("the call's end: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the call did not end")
		}
		e := execution(t, d, exec)
		if e.Outcome().Status != execdomain.Cancelled || e.CancelReason() != execdomain.ModelStop || e.CancelRequestedAt().IsZero() {
			t.Fatalf("exec %+v reason %q requested %v, want cancelled by the recorded model stop", e.Outcome(), e.CancelReason(), e.CancelRequestedAt())
		}
		if ns := notices(t, d, w.Branch); len(ns) != 0 {
			t.Fatalf("notices %+v, want none: the stop shows the result", ns)
		}
	}, matrix.Wrap(waits.Wrap))
}
