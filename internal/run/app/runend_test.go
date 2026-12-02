package app_test

import (
	"errors"
	"testing"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
)

func TestRunEndCompleted(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		if err := d.Stores.EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		if st, o := runStatus(t, d, w.Ref.Run); st != runapp.StatusEnded || o.Status != execdomain.Completed {
			t.Fatalf("run %s %+v", st, o)
		}
		root := execution(t, d, rootExec(t, d, w))
		if !root.IsEnded() || root.Outcome().Status != execdomain.Completed {
			t.Fatalf("root %s %+v", root.State(), root.Outcome())
		}
		if n := count(chunks(t, d, w), execdomain.ChunkSeal); n != 1 {
			t.Fatalf("%d seals, want 1", n)
		}
		if es := entries(t, d, w.Branch, w.Expected); len(es) != 0 {
			t.Fatalf("closing entries %+v on a branch with no open call", es)
		}
	})
}

func TestRunEndFailedClosesOpenCalls(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		rs := adopted(t, d, &w, 2)
		rs[1].Effect, rs[1].Approval = loopapp.EffectAsk, "m1"
		h, err := writes(d).RecordResults(ctx, w, rs)
		if err != nil {
			t.Fatal(err)
		}
		w.Expected = h.Head
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Failed(runevent.FailureInternal))
		if dangling, err := d.Stores.Conversation.Dangling(ctx, w.Branch, w.Ref.Run); err != nil || len(dangling) != 2 {
			t.Fatalf("dangling %v, %v, want 2 calls", dangling, err)
		}
		if err := d.Stores.EndRun(ctx, p); err != nil {
			t.Fatal(err)
		}
		es := entries(t, d, w.Branch, w.Expected)
		if len(es) != 3 {
			t.Fatalf("entries %+v, want a result node per call then failure", es)
		}
		for i, e := range es[:2] {
			n, ok := e.(wire.Node)
			if !ok || n.Role != wire.RoleTool || len(n.Parts) != 1 {
				t.Fatalf("entry %d %+v, want a tool node with one result", i, e)
			}
			if r, ok := n.Parts[0].(wire.ToolResult); !ok || r.Status != wire.ToolInterrupted {
				t.Fatalf("result %+v, want interrupted", n.Parts[0])
			}
		}
		last := es[1].(wire.Node)
		if f, ok := es[2].(wire.Failure); !ok || f.OnNode != last.ID || f.Kind != runevent.FailureInternal {
			t.Fatalf("third entry %+v, want failure on %s", es[2], last.ID)
		}
		for _, r := range rs {
			if e := execution(t, d, r.Exec); e.Outcome().Status != execdomain.Interrupted {
				t.Fatalf("tool exec %s %+v, want interrupted", r.Exec, e.Outcome())
			}
		}
		root := execution(t, d, rootExec(t, d, w))
		if root.Outcome().Status != execdomain.Failed || root.Outcome().FailureKind != runevent.FailureInternal {
			t.Fatalf("root %+v", root.Outcome())
		}
		if q, ok := question(t, d, w, rs[1]); !ok || concluded(t, d, q).Pending() {
			t.Fatalf("question %+v still pending", q)
		}
	})
}

func TestRunEndCanceledWritesNothing(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		stopFrom(t, d, w, execdomain.UserStop)
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Completed())
		if err := d.Stores.EndRun(ctx, p); !errors.Is(err, runapp.ErrCanceled) {
			t.Fatalf("Commit = %v, want ErrCanceled", err)
		}
		if st, _ := runStatus(t, d, w.Ref.Run); st == runapp.StatusEnded {
			t.Fatal("canceled commit ended the run")
		}
		if e := execution(t, d, rootExec(t, d, w)); e.IsEnded() {
			t.Fatal("canceled commit ended the root")
		}
		p = endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Stopped())
		if err := d.Stores.EndRun(ctx, p); err != nil {
			t.Fatalf("stopped Commit = %v", err)
		}
		if e := execution(t, d, rootExec(t, d, w)); e.Outcome().Status != execdomain.Cancelled {
			t.Fatalf("root %+v, want cancelled", e.Outcome())
		}
	})
}

func TestRunEndLostLeaseWritesNothing(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "1", time.Minute)
		round(t, d, &w)
		steal(t, d, in.Lease.Key, "other")
		p := endPlan(t, d, w.Ref.Run, in.Lease, rundomain.Failed(runevent.FailureInternal))
		if err := d.Stores.EndRun(ctx, p); !errors.Is(err, store.ErrLeaseLost) {
			t.Fatalf("Commit = %v, want ErrLeaseLost", err)
		}
		if st, _ := runStatus(t, d, w.Ref.Run); st == runapp.StatusEnded {
			t.Fatal("fenced commit ended the run")
		}
		if es := entries(t, d, w.Branch, w.Expected); len(es) != 0 {
			t.Fatalf("fenced commit wrote %+v", es)
		}
	})
}
