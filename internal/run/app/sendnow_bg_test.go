package app_test

import (
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// TestSendNowBackgroundsForeground: send-now moves the foreground child
// run to the background and wakes the parent, whose call then settles as
// moved, so the parent resumes instead of parking on it again; the child's
// later end does not turn that settlement into its result (the result
// reaches the parent's branch as a TaskNotice).
func TestSendNowBackgroundsForeground(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		park := delegationPark(t, w.Ref.Run, "c1")
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
		r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
		childExec := park.Outcome.Delegations[0].Exec
		gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
		if _, err := r.sendNow().Do(ctx, p1, runapp.SendInput{Branch: w.Branch, Key: "now", Message: text("now")}); err != nil {
			t.Fatal(err)
		}
		if execution(t, r.fx, childExec).Delivery() != execdomain.Background || attemptItem(t, r.fx, w.Ref.Run).WaitGen <= gen {
			t.Fatal("send-now did not background the child and wake the parent")
		}
		read := loop.Settlements{Exec: r.Exec}
		s, exists, err := read.ReadResult(ctx, childExec, tool.DeferDelegation)
		if err != nil {
			t.Fatal(err)
		}
		if !exists || s.Kind != ldomain.SettleMoved {
			t.Fatalf("settlement %+v exists=%v: the parent would park again on a call that went to the background", s, exists)
		}
		child := r.run(t, kernel.RunOf(childExec))
		r.drive = drivesDone
		r.attempt(t, runapp.Attempt{Run: child.ID, Lease: r.lease(t, child.ID)})
		if s, exists, err = read.ReadResult(ctx, childExec, tool.DeferDelegation); err != nil || !exists || s.Kind != ldomain.SettleMoved {
			t.Fatalf("after the child's end: %+v, exists=%v, %v", s, exists, err)
		}
		if ns := notices(t, r.fx, w.Branch); len(ns) != 1 {
			t.Fatalf("parent branch notices %d, want 1", len(ns))
		}
	})
}
