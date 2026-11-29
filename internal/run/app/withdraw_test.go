package app_test

import (
	"context"
	"slices"
	"testing"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// running claims the admitted run's own message, as its first boundary
// does, then queues a turn behind it on the busy branch and, when notice,
// a task notice.
func running(t *testing.T, d fx, w loopapp.Write, notice bool) {
	t.Helper()
	err := d.Loop().InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) error {
		r := runapp.InboxIn(d.Stores, l)
		if _, err := inboxapp.ClaimIn(ctx, r, w.Branch, w.Ref.Run, inboxdomain.RoundBoundary); err != nil {
			return err
		}
		if _, _, err := inboxapp.EnqueueIn(ctx, r, time.Now(), inboxapp.NewItem{Owner: owner, Branch: w.Branch,
			Kind: inboxdomain.Turn, Mode: inboxdomain.Queued, Key: "queued-turn",
			Content: inboxdomain.Content{Text: "rewrite me"}}); err != nil || !notice {
			return err
		}
		_, _, err := inboxapp.EnqueueIn(ctx, r, time.Now(), inboxapp.NewItem{Owner: owner, Branch: w.Branch,
			Kind: inboxdomain.TaskNotice, Mode: inboxdomain.Queued, Key: "x-bg",
			Content: inboxdomain.Content{Text: "done", Notice: toolsapp.TaskNotice("x-bg", execdomain.Completed)}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// pendingKinds lists the kinds of b's pending items.
func pendingKinds(t *testing.T, d fx, b kernel.BranchID) []inboxdomain.ItemKind {
	t.Helper()
	items, err := d.Inbox.Queue(ctx, owner, b)
	if err != nil {
		t.Fatal(err)
	}
	var out []inboxdomain.ItemKind
	for _, it := range items {
		if it.State() == inboxdomain.StatePending {
			out = append(out, it.Kind())
		}
	}
	return out
}

// withdrawnOnce checks the root's stream holds one inbox_withdrawn, before
// the seal: the user sees the withdraw once and before the end.
func withdrawnOnce(t *testing.T, d fx, w loopapp.Write) {
	t.Helper()
	names, _ := customs(t, chunks(t, d, w))
	n, i := 0, slices.Index(names, runevent.InboxWithdrawnName)
	for _, name := range names {
		if name == runevent.InboxWithdrawnName {
			n++
		}
	}
	if n != 1 || len(names) == 0 || names[len(names)-1] != "seal" || i > len(names)-2 {
		t.Fatalf("stream %v, want one inbox_withdrawn before the seal", names)
	}
}

// withdrawnItems counts b's withdrawn items.
func withdrawnItems(t *testing.T, d fx, b kernel.BranchID) int {
	t.Helper()
	var n int
	err := d.DB.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
		q := query.Of(rh)

		return q.QueryRow(`SELECT count(*) FROM inbox_items WHERE branch = ? AND state = ?`,
			string(b), string(inboxdomain.StateWithdrawn)).Scan(&n)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func wakeable(t *testing.T, d fx, b kernel.BranchID) bool {
	t.Helper()
	newest, _, err := d.Stores.Inbox.PendingWake(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	return newest != 0
}

// A turn queued while A runs; B records the user's stop; A's stopped end
// withdraws the turn once, its ItemWithdrawn before the root's seal, and
// leaves nothing to wake. With a task notice pending, the notice stays and
// is what wakes the branch (TestUserStopFromAnotherServerWithdrawsQueuedInputOnce,
// TestInboxStopWithdrawsQueuedInput, TestRunEndByUserStopWithdrawsQueuedInput,
// TestInboxStopWithoutPendingNotificationDoesNotRestart).
func TestUserStopFromAnotherServerWithdrawsQueuedInputOnce(t *testing.T) {
	t.Parallel()
	for _, notice := range []bool{false, true} {
		twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
			w, in := claimed(t, a, "1", time.Minute)
			open(t, a, w)
			running(t, a, w, notice)
			stopFrom(t, b, w, execdomain.UserStop)
			p := endPlan(t, a, w.Ref.Run, in.Lease, rundomain.Stopped())
			if err := a.Stores.EndRun(ctx, p); err != nil {
				t.Fatal(err)
			}
			if err := a.Stores.EndRun(ctx, p); err != nil {
				t.Fatalf("replayed end: %v", err)
			}
			withdrawnOnce(t, a, w)
			want := []inboxdomain.ItemKind(nil)
			if notice {
				want = []inboxdomain.ItemKind{inboxdomain.TaskNotice}
			}
			if k := pendingKinds(t, a, w.Branch); !slices.Equal(k, want) {
				t.Fatalf("pending %v, want %v", k, want)
			}
			if wakeable(t, a, w.Branch) != notice {
				t.Fatalf("wakeable = %v, want %v", !notice, notice)
			}
		})
	}
}

// Only the user's stop withdraws: a parent cascade, a delete and a failure
// keep the queued turn pending, so it is delivered by the next run
// (TestPlainCancellationKeepsQueuedInput). A drain ends no run and so
// withdraws nothing either.
func TestPlainCancellationKeepsQueuedInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		reason execdomain.CancelReason
		o      execdomain.Outcome
	}{
		{"parent cascade", execdomain.ParentCascade, rundomain.Stopped()},
		{"delete", execdomain.Deleted, rundomain.Stopped()},
		{"failure", "", rundomain.Failed("internal")},
		{"stopped without a record", "", rundomain.Stopped()},
	} {
		t.Run(c.name, func(t *testing.T) {
			twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
				w, in := claimed(t, a, "1", time.Minute)
				running(t, a, w, false)
				if c.reason != "" {
					stopFrom(t, b, w, c.reason)
				}
				if err := a.Stores.EndRun(ctx, endPlan(t, a, w.Ref.Run, in.Lease, c.o)); err != nil {
					t.Fatal(err)
				}
				if k := pendingKinds(t, a, w.Branch); !slices.Equal(k, []inboxdomain.ItemKind{inboxdomain.Turn}) {
					t.Fatalf("pending %v, want the turn kept", k)
				}
				if !wakeable(t, a, w.Branch) {
					t.Fatal("the kept turn does not wake the branch")
				}
			})
		})
	}
}

// The holder died: its lease lapses, B records the user's stop, and the
// reclaiming attempt ends the run stopped, withdrawing the turn once
// (TestUserStopOfDeadHoldersRunWithdrawsQueuedInputOnce).
func TestUserStopOfDeadHoldersRunWithdrawsQueuedInputOnce(t *testing.T) {
	t.Parallel()
	twoProcs(t, time.Minute, func(t *testing.T, a, b fx) {
		w, in := claimed(t, a, "1", time.Minute)
		running(t, a, w, false)
		stopFrom(t, b, w, execdomain.UserStop)
		crash(t, a, in)
		again := claim(t, b, w.Ref.Run, time.Minute)
		// The reclaiming attempt reads the stop on the root row.
		attempts := runapp.NewAttempts(runapp.AttemptsDeps{Runs: b.Runs,
			Branches: b.Stores.Conversation, Stores: b.Stores, Stops: b.Exec})
		res, err := attempts.RunAttempt(ctx, runapp.Attempt{Run: w.Ref.Run, Exec: rootExec(t, b, w),
			Lease: again.Lease})
		if err != nil || res.Kind != runapp.ResultDone {
			t.Fatalf("RunAttempt = %+v, %v", res, err)
		}
		if st, o := runStatus(t, b, w.Ref.Run); st != runapp.StatusEnded || o.Status != execdomain.Cancelled {
			t.Fatalf("run %s %+v, want stopped", st, o)
		}
		if n := withdrawnItems(t, b, w.Branch); n != 1 {
			t.Fatalf("%d withdrawn items, want the queued turn once", n)
		}
		if k := pendingKinds(t, b, w.Branch); len(k) != 0 {
			t.Fatalf("pending %v after the user's stop", k)
		}
	})
}

// A user stop recorded before the run opens its stream does not end the
// execution ahead of EndRun: OpenStream writes the GenStart, and EndRun still
// withdraws the queued turn once and clears the branch's activity row.
func TestUserStopBeforeOpenStreamWithdrawsQueuedInput(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		running(t, d, w, false)
		if _, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: w.Exec, Reason: execdomain.UserStop}); err != nil {
			t.Fatal(err)
		}
		if _, err := writes(d).OpenStream(ctx, w, 1, loopapp.Resume{}); err != nil {
			t.Fatal(err)
		}
		if e := execution(t, d, w.Exec); e.IsEnded() {
			t.Fatalf("OpenStream ended the run early: %s", e.State())
		}
		if err := d.Stores.EndRun(ctx, endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Stopped())); err != nil {
			t.Fatal(err)
		}
		withdrawnOnce(t, d, w)
		if k := pendingKinds(t, d, w.Branch); len(k) != 0 {
			t.Fatalf("pending %v, want the queued turn withdrawn", k)
		}
		err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			e, ok, err := d.Activity(tx).Entries.Get(ctx, w.Branch)
			if err != nil {
				return err
			}
			if !ok {
				t.Fatal("activity entry absent")
			}
			if actdomain.Status(e) != actdomain.StatusIdle || len(e.PendingInputs) != 0 {
				t.Fatalf("activity status=%s pending=%v, want idle with no pending inputs", actdomain.Status(e), e.PendingInputs)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
