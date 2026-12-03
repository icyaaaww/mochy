package app_test

import (
	"errors"
	"testing"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// userTexts are the contents of b's user nodes, in path order.
func userTexts(t *testing.T, d fx, b kernel.BranchID) []string {
	t.Helper()
	h, err := d.Stores.Conversation.ReadMessages(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, n := range messagesOf(t, h) {
		if n.Meta.Kind == wire.RoleUser {
			out = append(out, n.Msg.Content)
		}
	}
	return out
}

// TestStopBeforeFirstClaimKeepsFirstMessage (audit 14): a stop committed
// after the admission and before the run's first claim keeps the run's own
// message in history, ends the stream stopped and leaves the inbox empty:
// the first message never was an inbox item.
func TestStopBeforeFirstClaimKeepsFirstMessage(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		out, lease := r.admitOn(t, "k1")
		if it := listed(t, r.fx, out.Branch); it.ActiveRun == nil {
			t.Fatal("direct admission did not list running")
		}
		if got := userTexts(t, r.fx, out.Branch); len(got) != 1 || got[0] != "k1" {
			t.Fatalf("history after admission = %q, want the first message", got)
		}
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) {
			t.Fatal("drove a stopped run")
			return loop.DriveResult{}, nil
		}
		if _, err := r.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: out.Exec, Reason: execdomain.UserStop}); err != nil {
			t.Fatal(err)
		}
		if res := r.attempt(t, runapp.Attempt{Run: out.Run, Lease: lease}); res.Kind != runapp.ResultDone {
			t.Fatalf("result = %+v", res)
		}
		if got := r.run(t, out.Run).Outcome; got.Status != domain.Stopped().Status {
			t.Fatalf("outcome = %+v, want stopped", got)
		}
		if got := userTexts(t, r.fx, out.Branch); len(got) != 1 || got[0] != "k1" {
			t.Fatalf("history after the stop = %q, want the first message kept", got)
		}
		if n := r.pendingTurns(t, out.Branch); n != 0 {
			t.Fatalf("inbox holds %d items, want none", n)
		}
		if it := listed(t, r.fx, out.Branch); it.ActiveRun != nil || !it.Unread {
			t.Fatalf("finished admission: active %v unread %v", it.ActiveRun, it.Unread)
		}
		w := loop.Write{Ref: ldomain.AttemptRef{Run: out.Run}}
		if got := sealOf(t, chunks(t, r.fx, w)); got.Status != execdomain.Cancelled {
			t.Fatalf("seal = %+v, want stopped", got)
		}
	})
}

// TestWakeAdmissionMovesQueuedTurn: a turn queued on a busy branch is
// written into history by the wake run's admission, as the delivered node
// the client knows it by (ClientID inbox_<seq>), and claimed by that run,
// so the run's first OpenStream shows its inbox_delivered.
func TestWakeAdmissionMovesQueuedTurn(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := r.idle(t, "1")
		busy := r.send(t, w.Branch, "busy")
		q := r.send(t, w.Branch, "later")
		if busy.Queued || !q.Queued {
			t.Fatalf("sends = %+v, %+v; want a run, then a queued turn", busy, q)
		}
		lease := r.lease(t, busy.Run)
		r.attempt(t, runapp.Attempt{Run: busy.Run, Lease: lease})
		job := runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: w.Branch}
		if err := r.wakes().WakeOnFacts(ctx, job, "item1"); err != nil {
			t.Fatal(err)
		}
		wake, err := r.Runs.Last(ctx, w.Branch)
		if err != nil || wake.Kind != domain.KindWake {
			t.Fatalf("last run = %+v, %v; want the wake run", wake, err)
		}
		h, err := r.Stores.Conversation.ReadMessages(ctx, w.Branch)
		if err != nil {
			t.Fatal(err)
		}
		ms := messagesOf(t, h)
		last := ms[len(ms)-1]
		if last.ID != loop.InputNodeID(inboxdomain.ItemID(q.Item)) {
			t.Fatalf("last node %s, want the queued turn's", last.ID)
		}
		if last.Meta.Origin.Run != wake.ID || last.Meta.ClientID == "" || last.Msg.Content != "later" {
			t.Fatalf("moved node %+v, want the wake run's delivered turn", last.Meta)
		}
		if n := r.pendingTurns(t, w.Branch); n != 0 {
			t.Fatalf("inbox holds %d items after the wake admission", n)
		}
		claimed, err := r.Stores.Inbox.Claimed(ctx, wake.ID)
		if err != nil || len(claimed) != 1 || string(claimed[0].ID()) != q.Item {
			t.Fatalf("claimed by the wake run %+v, %v", claimed, err)
		}
	})
}

// TestAdmitWhileKeyHeldQueues: the branch's last run has ended
// but its work item still holds the writer key. A send then queues its
// message as a busy branch does and wakes the branch; the wake waits
// (ErrBranchHeld, retried by its item) until the key is let go, then
// admits the run with the message moved into history.
func TestAdmitWhileKeyHeldQueues(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		if err := r.EndRun(ctx, endPlan(t, r.fx, w.Ref.Run, w.Ref.Lease, domain.Completed())); err != nil {
			t.Fatal(err)
		}
		before := r.runCount(t)
		out := r.send(t, w.Branch, "k2")
		if !out.Queued || r.runCount(t) != before || r.pendingTurns(t, w.Branch) != 1 {
			t.Fatalf("send = %+v, %d new runs, %d pending; want queued", out, r.runCount(t)-before, r.pendingTurns(t, w.Branch))
		}
		if again := r.send(t, w.Branch, "k2"); !again.Queued || !again.Replayed || again.Item != out.Item {
			t.Fatalf("resend = %+v, want a replay of %s", again, out.Item)
		}
		job := runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: w.Branch}
		if err := r.wakes().WakeOnFacts(ctx, job, "item1"); !errors.Is(err, runapp.ErrBranchHeld) {
			t.Fatalf("wake on a held key = %v, want ErrBranchHeld", err)
		}
		if r.runCount(t) != before {
			t.Fatal("a wake on a held key admitted a run")
		}
		release(t, r.fx, w.Ref.Lease)
		if err := r.wakes().WakeOnFacts(ctx, job, "item1"); err != nil {
			t.Fatal(err)
		}
		if r.runCount(t) != before+1 || r.pendingTurns(t, w.Branch) != 0 {
			t.Fatalf("after the release: %d new runs, %d pending; want 1, 0", r.runCount(t)-before, r.pendingTurns(t, w.Branch))
		}
		if got := userTexts(t, r.fx, w.Branch); len(got) != 2 || got[1] != "k2" {
			t.Fatalf("history users %q, want the queued message moved in", got)
		}
	})
}
