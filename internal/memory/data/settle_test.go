package data_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// settlePostRun runs a post-run item for t.
func settlePostRun(f *fx, t app.Task) workdomain.Outcome {
	f.t.Helper()
	payload, err := json.Marshal(t)
	must(f.t, "encode task", err)
	return f.svc.PostRun(f.ctx(), workapp.AttemptInput{Payload: payload})
}

// A post-run item takes the run's model as the last text model only while
// memory is on and no reset came after the run.
func TestSettlePostRunOnlyWithinItsEpoch(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		b := fenceBranch("src")
		task := app.Task{Owner: f.owner, ScopeID: domain.DefaultScopeID, Epoch: 0, Branch: b, Run: fenceRun("fg"),
			Model: "m-old", Succeeded: true}
		must(t, "reset", f.svc.Reset(f.ctx(), f.owner))
		if out := settlePostRun(f, task); out.Kind != workdomain.OutcomeSucceeded {
			t.Fatalf("stale post-run outcome = %+v", out)
		}
		if got := f.state().LastToolModel; got != "" {
			t.Fatalf("a post-run item from before the reset set last_tool_model %q", got)
		}

		task.Epoch, task.Model = f.state().ResetEpoch, "m-new"
		f.enable(false)
		settlePostRun(f, task)
		if got := f.state().LastToolModel; got != "" {
			t.Fatalf("a post-run item with memory off set last_tool_model %q", got)
		}
		f.enable(true)
		settlePostRun(f, task)
		if got := f.state().LastToolModel; got != "m-new" {
			t.Fatalf("last_tool_model = %q, want the run's model", got)
		}
	})
}

// With generate_memories off, a new session's cursor never becomes due.
func TestSettleGenerationOffLeavesNewSessionsUnextracted(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db, func(c *domain.Config) { c.GenerateMemories = false })
		f.enable(true)
		b := fenceBranch("src")
		fenceForeground(f, b)
		c, ok := fenceCursor(f, b)
		if !ok || !c.Closed || c.DueAt != nil {
			t.Fatalf("cursor = %+v (found %v), want closed and never due", c, ok)
		}
	})
}

// A source tainted while its librarian ran is not advanced, and the run's
// cleanup is asked to retract it.
func TestSettleTaintedSourceIsRetractedNotAdvanced(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		b := fenceBranch("src")
		fenceForeground(f, b)
		run := fenceRun("lib")
		if !fenceAcquire(f, run, domain.ActiveTarget{Branch: b, ToSeq: 6}, 0) {
			t.Fatal("slot not acquired")
		}
		f.inTx(func(_ context.Context, _ store.Tx, r app.Repos) error {
			_, err := r.V2.MarkCursorTainted(f.owner, domain.DefaultScopeID, b)
			return err
		})
		must(t, "librarian end", fenceEnd(f, fenceLibrarian(f, run, true)))
		if c, _ := fenceCursor(f, b); c.BranchUpToSeq != 0 {
			t.Fatalf("tainted source advanced to %d", c.BranchUpToSeq)
		}
		if task := fenceCleanup(f, run); task.Retract != b {
			t.Fatalf("cleanup retracts %q, want the tainted source %q", task.Retract, b)
		}
		if st := f.state(); st.ActiveRunID != "" {
			t.Fatalf("slot still held by %q", st.ActiveRunID)
		}
	})
}

// A pass that settles every due branch, with nothing left to read, schedules
// the next pass at the next branch's own due time, not a probe period later.
func TestSettleNextPassAtTheNextBranchDue(t *testing.T) {
	t.Parallel()
	runMatrix(t, func(t *testing.T, db store.DB) {
		f, _ := fenceFx(t, db)
		fenceForeground(f, fenceBranch("a"))
		f.advance(domain.ShortChatIdleDelay + time.Second)
		fenceForeground(f, fenceBranch("b"))
		if _, ok := f.run(app.KindMaintain); !ok {
			t.Fatal("no maintenance due for the first branch")
		}
		f.advance(domain.ShortChatIdleDelay + time.Second)
		if _, ok := f.claim(app.KindMaintain); !ok {
			t.Fatal("the next pass is not due at the second branch's due time")
		}
	})
}
