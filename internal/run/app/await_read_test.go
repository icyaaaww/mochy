package app_test

import (
	"context"
	"strings"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
)

// Ports of 910e189 TestProcessReadSettlesAfterMessageCommit and data
// TestAppendRunMessageCommitsProcessRead: how far a call read a command
// commits with the call's result, in its Tx; a result that does not
// commit leaves it as it was.
func TestReadCommitsWithItsResult(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w, _ := claimed(t, d, "1", 0)
		rs := adopted(t, d, &w, 2)
		bg, rd := &rs[0], &rs[1]
		bg.Effect, bg.Node = loopapp.EffectBackground, result(w, *bg, "running", false)
		bg.Deferred = &tool.Deferred{Kind: tool.DeferBackground, Exec: bg.Exec, Pos: bg.Key.Pos(), Handle: []byte("h")}
		bg.Read = &tool.ProcessRead{Session: bg.Exec, Offset: 9}
		rd.Effect, rd.Node = loopapp.EffectEnd, result(w, *rd, "read", false)
		rd.Read = &tool.ProcessRead{Session: bg.Exec, Offset: 20, Exit: true}
		stale := w
		head, err := writes(d).RecordResults(ctx, w, rs[:1])
		if err != nil {
			t.Fatal(err)
		}
		if r := execution(t, d, bg.Exec).Read(); r.Offset != 9 || r.Exit {
			t.Fatalf("after the receipt: %+v, want offset 9", r)
		}
		// A replay at the old head commits nothing: the read stays.
		if _, err := writes(d).RecordResults(ctx, stale, rs[1:]); err == nil {
			t.Fatal("a result at a stale head committed")
		}
		if r := execution(t, d, bg.Exec).Read(); r.Offset != 9 || r.Exit {
			t.Fatalf("after a failed commit: %+v", r)
		}
		w.Expected = head.Head
		if _, err := writes(d).RecordResults(ctx, w, rs[1:]); err != nil {
			t.Fatal(err)
		}
		if r := execution(t, d, bg.Exec).Read(); r.Offset != 20 || !r.Exit {
			t.Fatalf("after the read: %+v, want offset 20 with the exit", r)
		}
	})
}

// Port of 910e189 TestExecExitSeenByWriteStdinIsNotNotified, against
// TestCompletionNotifiesWhenExitWasNotObserved: a command whose exit a
// read returned ends without a notice; one whose exit no read saw ends
// with one.
func TestExitReadIsNotNotified(t *testing.T) {
	for _, seen := range []bool{true, false} {
		both(t, func(t *testing.T, d fx) {
			w, exec, in := awaiting(t, d)
			if seen {
				err := d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					return d.Exec.RecordReadIn(ctx, d.Exec.Unit(tx), exec, "reader", 5, true)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			job := awaitJob(d.Stores, execapp.NewToolExecs(d.Exec), returns("Process exited with code 0\nOutput:\n", false), d.Exec)
			if err := job.Run(ctx, awaitPayloadOf(w, exec), in.Lease, nil); err != nil {
				t.Fatal(err)
			}
			e := execution(t, d, exec)
			if e.State() != execdomain.StateDelivered || e.Outcome().Status != execdomain.Completed {
				t.Fatalf("exec %s %+v", e.State(), e.Outcome())
			}
			want := 1
			if seen {
				want = 0
			}
			if ns := notices(t, d, w.Branch); len(ns) != want {
				t.Fatalf("seen=%v: notices %d, want %d", seen, len(ns), want)
			}
		})
	}
}

// Ports of 910e189 TestBackgroundHintsWakeConversationOncePerHint and
// data TestBackgroundNotifyRunningIsIdempotentAndStopsAfterCompletion: each
// hint of a running command queues one running notice saying it may wait
// for input; a hint repeated by the same attempt adds nothing; once the
// command ended, a hint writes nothing; a hint whose lease is lost writes
// nothing and leaves the command running.
func TestAwaitingInputNotices(t *testing.T) {
	both(t, func(t *testing.T, d fx) {
		w, exec, in := awaiting(t, d)
		hinted := func(ctx context.Context, sc toolrt.AwaitScope, dd tool.Deferred, em toolrt.Emitter) (toolrt.Outcome, error) {
			sc.Hint("Continue? [y/N] ")
			sc.Hint("Again? ")
			return returns("Process exited with code 0\nOutput:\n", false)(ctx, sc, dd, em)
		}
		if err := runapp.AwaitingInput(d.Stores, ctx, kernel.LeaseRef{Key: in.Lease.Key, Gen: in.Lease.Gen + 1}, exec, 1, "x"); err == nil {
			t.Fatal("a hint under a lease that is not held wrote")
		}
		if e := execution(t, d, exec); e.IsEnded() {
			t.Fatal("a lost hint ended the command")
		}
		if err := runapp.AwaitingInput(d.Stores, ctx, in.Lease, exec, 1, "Continue? [y/N] "); err != nil {
			t.Fatal(err)
		}
		job := awaitJob(d.Stores, execapp.NewToolExecs(d.Exec), hinted, d.Exec)
		if err := job.Run(ctx, awaitPayloadOf(w, exec), in.Lease, nil); err != nil {
			t.Fatal(err)
		}
		ns := notices(t, d, w.Branch)
		var running, done int
		for _, n := range ns {
			switch n.Content().Notice.Status {
			case "running":
				running++
				if !strings.Contains(n.Content().Text, "may be waiting for input") ||
					!strings.Contains(n.ModelText(), `status="running"`) {
					t.Errorf("hint notice %q", n.ModelText())
				}
			case "completed":
				done++
			}
		}
		if running != 2 || done != 1 {
			t.Fatalf("notices: %d running, %d completed; want 2 and 1", running, done)
		}
		if err := runapp.AwaitingInput(d.Stores, ctx, in.Lease, exec, 3, "late"); err != nil {
			t.Fatal(err)
		}
		if got := len(notices(t, d, w.Branch)); got != len(ns) {
			t.Fatalf("a hint after the end added a notice: %d, was %d", got, len(ns))
		}
	})
}
