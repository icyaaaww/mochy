package app_test

import (
	"errors"
	"strings"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// parkOn is the loop parked on one delegation of in by call c, the run's
// first execution.
func parkOn(t *testing.T, run kernel.RunID, c kernel.NodeID, in runapp.DelegationIntent) loop.DriveResult {
	t.Helper()
	intent, err := runapp.EncodeIntent(in)
	if err != nil {
		t.Fatal(err)
	}
	d := tool.Deferred{Kind: tool.DeferDelegation, Pos: tool.Pos{Path: string(c)},
		Exec: kernel.DeriveExecID(string(run), kernel.Pos{Round: 1}), Intent: intent}
	return loop.DriveResult{Kind: loop.Parked, Outcome: ldomain.AttemptOutcome{Delegations: []tool.Deferred{d}}}
}

// spawn parks w's run on in and returns the child run it admitted.
func spawn(t *testing.T, r *rig, w loop.Write, in runapp.DelegationIntent) rundomain.Record {
	t.Helper()
	park := parkOn(t, w.Ref.Run, "c1", in)
	r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
	if res := r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease}); res.Kind != runapp.ResultWait {
		t.Fatalf("park = %+v", res)
	}
	return r.run(t, kernel.RunOf(park.Outcome.Delegations[0].Exec))
}

// Old TestRepos_CreateAgentBranchForksWithoutEnvironment and
// TestSubagentLeavesPresetAndParentUntouched: a sub-agent's branch, a new
// tree's or a fork of the parent's, has an environment of its own with no
// focus and no machine, and the parent keeps its own; a default sub-agent
// opens a tree of its own titled by its task, a fork grows on the parent's
// tree.
func TestSubagentBranchStartsWithoutEnvironment(t *testing.T) {
	t.Parallel()
	for _, fork := range []bool{false, true} {
		oneRig(t, func(t *testing.T, r *rig) {
			w := answered(t, r.fx, "1")
			focus(t, r.fx, w.Branch, "m1")
			child := spawn(t, r, w, runapp.DelegationIntent{Task: "find it", Title: "Explore", Fork: fork, Call: "call_1"})
			if (child.Tree == w.Tree) != fork || child.Branch == w.Branch {
				t.Fatalf("fork=%t: child on %s/%s, parent %s/%s", fork, child.Tree, child.Branch, w.Tree, w.Branch)
			}
			if e := env(t, r.fx, child.Branch); !e.Focus().None() || len(e.Mounts()) != 0 {
				t.Fatalf("fork=%t: child env focus %+v mounts %+v", fork, e.Focus(), e.Mounts())
			}
			if e := env(t, r.fx, w.Branch); e.Focus().Machine != "m1" {
				t.Fatalf("parent focus %+v", e.Focus())
			}
			if e := execution(t, r.fx, child.Exec()); e.Label().Tool != runapp.AgentTool || e.Label().Call != "call_1" {
				t.Fatalf("child exec label %+v", e.Label())
			}
		})
	}
}

// Old TestSendNowBeforeParkMovesTheChildrenAtPark and
// TestSendNowBeforeParkMovesTheDelegatedChild: a send-now that arrived
// while the delegating round still ran moves the children to the
// background as the park admits them and wakes the parent at once; without
// one the child waits in the foreground (B03).
func TestSendNowBeforeParkMovesTheChildrenAtPark(t *testing.T) {
	t.Parallel()
	for _, sent := range []bool{true, false} {
		oneRig(t, func(t *testing.T, r *rig) {
			w := answered(t, r.fx, "1")
			if sent {
				if _, err := r.sendNow().Do(ctx, p1, runapp.SendInput{Branch: w.Branch, Key: "now", Message: text("now")}); err != nil {
					t.Fatal(err)
				}
			}
			gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
			child := spawn(t, r, w, runapp.DelegationIntent{Task: "work", Title: "Child"})
			moved := execution(t, r.fx, child.Exec()).Delivery() == execdomain.Background
			woken := attemptItem(t, r.fx, w.Ref.Run).WaitGen > gen
			if moved != sent || woken != sent {
				t.Fatalf("send-now %t: child moved %t, parent woken %t", sent, moved, woken)
			}
		})
	}
}

// Old TestAgentToolInBackgroundWakesTheParent (the park half): a call that
// asks for the background admits its child there and wakes the parent at
// once, which settles the call with the started receipt.
func TestBackgroundSubagentWakesTheParentAtOnce(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		gen := attemptItem(t, r.fx, w.Ref.Run).WaitGen
		child := spawn(t, r, w, runapp.DelegationIntent{Task: "slow", Title: "Slow", Background: true})
		if execution(t, r.fx, child.Exec()).Delivery() != execdomain.Background || attemptItem(t, r.fx, w.Ref.Run).WaitGen <= gen {
			t.Fatal("background child not admitted in the background, or the parent not woken")
		}
		s, exists, err := loop.Settlements{Exec: r.Exec}.ReadResult(ctx, child.Exec(), tool.DeferDelegation)
		if err != nil || !exists || s.Kind != ldomain.SettleMoved {
			t.Fatalf("settlement %+v exists=%v %v", s, exists, err)
		}
	})
}

// Old TestAgentToolDepthLimit, TestAgentToolForkCountsDepthFromItsBranch
// and TestAgentToolForkCannotForkAgain: sub-agents nest at most three
// levels, counted along the run that delegates; a fork may not fork.
func TestDelegationsCheckTheSpawnTree(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		check := runapp.NewDelegations(r.Runs, r.Stores.Conversation)
		w := answered(t, r.fx, "1")
		fresh := runapp.DelegationIntent{Task: "p", Title: "Deeper"}
		forkAgain := runapp.DelegationIntent{Task: "p", Title: "Again", Fork: true}
		if err := check.Check(ctx, owner, w.Ref.Run, forkAgain); err != nil {
			t.Fatalf("a user run may fork: %v", err)
		}
		// Three levels: each child is driven to park on the next.
		parent := w.Ref.Run
		lease := w.Ref.Lease
		var fork rundomain.Record
		for level := 1; level <= 3; level++ {
			in := fresh
			in.Fork = level == 1
			park := parkOn(t, parent, kernel.NodeID("c"), in)
			r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
			r.attempt(t, runapp.Attempt{Run: parent, Lease: lease})
			child := r.run(t, kernel.RunOf(park.Outcome.Delegations[0].Exec))
			if level == 1 {
				fork = child
			}
			parent, lease = child.ID, r.lease(t, child.ID)
		}
		if err := check.Check(ctx, owner, fork.ID, forkAgain); !errors.Is(err, runapp.ErrDelegateForkAgain) {
			t.Fatalf("a fork forking again: %v", err)
		}
		if err := check.Check(ctx, owner, fork.ID, fresh); err != nil {
			t.Fatalf("level 2 delegating: %v", err)
		}
		if err := check.Check(ctx, owner, parent, fresh); err == nil || !strings.Contains(err.Error(), "at most 3 levels") {
			t.Fatalf("level 4: %v", err)
		}
		if err := check.Check(ctx, owner, "", fresh); !errors.Is(err, runapp.ErrDelegateOutsideRun) {
			t.Fatalf("outside a run: %v", err)
		}
	})
}

// Old TestAgentToolContinuesDirectChild (the refusal half) and
// TestAgentFollowUpToARunningChildIsRefused is superseded: a follow-up
// accepts a direct sub-agent whether it is running or idle.
func TestDelegationsCheckTheSession(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		check := runapp.NewDelegations(r.Runs, r.Stores.Conversation)
		w := answered(t, r.fx, "1")
		child := spawn(t, r, w, runapp.DelegationIntent{Task: "p", Title: "Worker"})
		follow := runapp.DelegationIntent{Task: "again", Session: child.Branch}
		if err := check.Check(ctx, owner, w.Ref.Run, follow); err != nil {
			t.Fatalf("follow-up to a running child: %v", err)
		}
		r.drive = drivesDone
		r.attempt(t, runapp.Attempt{Run: child.ID, Lease: r.lease(t, child.ID)})
		if err := check.Check(ctx, owner, w.Ref.Run, follow); err != nil {
			t.Fatalf("follow-up to an ended child: %v", err)
		}
		other := answered(t, r.fx, "2")
		if err := check.Check(ctx, owner, w.Ref.Run, runapp.DelegationIntent{Task: "x", Session: other.Branch}); err == nil ||
			!strings.Contains(err.Error(), "is not a sub-agent started by this conversation") {
			t.Fatalf("foreign session: %v", err)
		}
	})
}

// Old TestAgentToolContinuesDirectChild, TestAgentToolContinuationKeepsChildConfig
// and TestSubagentFollowUpIsANewTask: session_id runs the child's branch
// again, a new run with the config the branch last ran with and the
// follow-up as its message, the earlier run as it ended.
func TestSubagentFollowUpRunsTheChildsBranchAgain(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		first := spawn(t, r, w, runapp.DelegationIntent{Task: "first", Title: "Worker"})
		r.drive = drivesDone
		r.attempt(t, runapp.Attempt{Run: first.ID, Lease: r.lease(t, first.ID)})
		r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
		w2 := answered(t, r.fx, "2")
		park := parkOn(t, w2.Ref.Run, "c2", runapp.DelegationIntent{Task: "second", Session: first.Branch})
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
		r.mu.Lock()
		resolvedBefore := len(r.resolved)
		r.mu.Unlock()
		r.attempt(t, runapp.Attempt{Run: w2.Ref.Run, Lease: w2.Ref.Lease})
		next := r.run(t, kernel.RunOf(park.Outcome.Delegations[0].Exec))
		if next.ID == first.ID || next.Branch != first.Branch || next.Tree != first.Tree || !r.run(t, first.ID).Ended() {
			t.Fatalf("follow-up %+v, first %+v", next, first)
		}
		r.mu.Lock()
		got := r.resolved[resolvedBefore:]
		r.mu.Unlock()
		if len(got) != 1 || got[0].branch != first.Branch || got[0].sel != nil {
			t.Fatalf("follow-up resolved %+v, want the child branch's last config", got)
		}
		if users := userTexts(t, r.fx, first.Branch); users[len(users)-1] != "second" {
			t.Fatalf("child branch users %q", users)
		}
	})
}

// Old TestRepos_DeletingParentKeepsChildren: a default sub-agent's tree is
// its own, so deleting the parent's branch leaves it.
func TestDeletingTheParentKeepsTheSubagent(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		child := spawn(t, r, w, runapp.DelegationIntent{Task: "p", Title: "Kept"})
		r.drive = drivesDone
		r.attempt(t, runapp.Attempt{Run: child.ID, Lease: r.lease(t, child.ID)})
		r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease})
		r.deleteBranch(t, w.Branch)
		if st, err := r.Stores.Conversation.Status(ctx, child.Branch); err != nil || st.Deleted {
			t.Fatalf("sub-agent branch deleted %t, %v", st.Deleted, err)
		}
	})
}
