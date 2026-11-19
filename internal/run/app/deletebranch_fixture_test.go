package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// sibling admits run id forked before the first node of w's tree and
// claims it: a second branch running beside w's.
func sibling(t *testing.T, d fx, w loopapp.Write, id string) loopapp.Write {
	t.Helper()
	b := commitFork(t, d, id, w.Tree, rundomain.ForkFromRoot(w.Tree))
	in := claim(t, d, kernel.RunID("r-"+id), time.Minute)
	w = runWrite(t, d, kernel.RunID("r-"+id), in.Lease)
	if w.Branch != b {
		t.Fatalf("sibling on %s, want %s", w.Branch, b)
	}
	return w
}

// state is exec's state and cancel reason.
func state(t *testing.T, d fx, exec kernel.ExecID) (execdomain.State, execdomain.CancelReason) {
	t.Helper()
	e := execution(t, d, exec)
	if e == nil {
		t.Fatalf("exec %s missing", exec)
	}
	return e.State(), e.CancelReason()
}

func wantCancelled(t *testing.T, d fx, execs ...kernel.ExecID) {
	t.Helper()
	for _, x := range execs {
		if st, r := state(t, d, x); st != execdomain.StateStopping || r != execdomain.Deleted {
			t.Errorf("%s: %s %q, want cancel requested for the delete", x, st, r)
		}
	}
}

func wantLive(t *testing.T, d fx, execs ...kernel.ExecID) {
	t.Helper()
	for _, x := range execs {
		if st, _ := state(t, d, x); st != execdomain.StateLive {
			t.Errorf("%s: %s, want live", x, st)
		}
	}
}

// attemptItem is the state and wait generation of run's run.attempt item.
func attemptItem(t *testing.T, d fx, run kernel.RunID) workdomain.ItemSnapshot {
	t.Helper()
	it, _, err := d.Work.Get(ctx, workapp.RefKey(runapp.KindAttempt, workdomain.DedupeKey(run)))
	if err != nil {
		t.Fatal(err)
	}
	return it.Snapshot()
}

// queueTurn queues a turn on b.
func queueTurn(t *testing.T, d fx, b kernel.BranchID, key string) inboxdomain.Item {
	t.Helper()
	var it inboxdomain.Item
	err := d.Loop().InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) (err error) {
		it, _, err = inboxapp.EnqueueIn(ctx, runapp.InboxIn(d.Stores, l), time.Now(), inboxapp.NewItem{Owner: owner, Branch: b,
			Kind: inboxdomain.Turn, Mode: inboxdomain.Queued, Key: inboxdomain.IdempotencyKey(key),
			Content: inboxdomain.Content{Text: "later"}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return it
}

// itemState reads an inbox item's state.
func itemState(t *testing.T, d fx, id inboxdomain.ItemID) inboxdomain.ItemState {
	t.Helper()
	var st inboxdomain.ItemState
	err := d.Loop().InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) error {
		it, _, err := runapp.InboxIn(d.Stores, l).Items.Get(ctx, id)
		st = it.State()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// deleteBranch is run's branch delete on d's stores.
func deleteBranch(d fx) runapp.DeleteBranch { return runapp.NewDeleteBranch(d.DeleteDeps()) }

// rollbackDB fails every Tx after fn ran: the delete's DB error.
type rollbackDB struct{ store.DB }

var errInjected = errors.New("injected db error")

func (db rollbackDB) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error {
	return db.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := fn(ctx, tx); err != nil {
			return err
		}
		return errInjected
	}, opts...)
}
