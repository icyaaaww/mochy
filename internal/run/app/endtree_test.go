package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	workapp "github.com/mochyai/mochy/internal/work/app"
)

// level is one claimed run of a delegation chain: its write at its head
// and its claim.
type level struct {
	w  loopapp.Write
	in workapp.AttemptInput
}

// delegate commits node n on parent's branch and admits a foreground
// child forked there under parent's lease, as run's Delegate does, then
// claims the child. tag keeps the ids of one test apart.
func delegate(t *testing.T, d fx, parent *level, tag string) level {
	t.Helper()
	open(t, d, parent.w)
	n := kernel.NodeID("n-" + tag)
	res, err := writes(d).CommitRound(ctx, parent.w, assistant(parent.w, string(n)))
	if err != nil {
		t.Fatal(err)
	}
	parent.w.Expected = res.Head
	pr, err := d.Runs.Get(ctx, parent.w.Ref.Run)
	if err != nil {
		t.Fatal(err)
	}
	target := rundomain.Fork(parent.w.Tree, n)
	at := rundomain.Placement{Exec: kernel.ExecID("r-" + tag), Tree: parent.w.Tree, Branch: kernel.BranchID("b-" + tag)}
	req := rundomain.AdmitRequest{Owner: owner, Target: target, AdmitKey: rundomain.AdmitKey("k-" + tag), Kind: rundomain.KindDelegated,
		Config: rundomain.ConfigSnapshot{Body: []byte("{}"), Mode: agentdomain.ModeChat}, Lineage: rundomain.ChildLineage(pr)}
	child, err := rundomain.Admit(req, at, nil, convdomain.BranchStatus{Tree: parent.w.Tree}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.Stores.Admit(ctx, runapp.AdmissionPlan{Owner: child.Owner, Run: &child, Branch: at.Branch, Tree: at.Tree,
		RootBranch: child.Lineage.RootBranch, Key: req.AdmitKey, Target: target,
		Message: &msg.Message{Role: "user", Content: "task"}, ToolCall: rundomain.ToolCallID("call-" + tag)})
	if err != nil {
		t.Fatal(err)
	}
	in := claim(t, d, child.ID, time.Minute)
	return level{w: runWrite(t, d, child.ID, in.Lease), in: in}
}

// endedTx is the xid of the Tx that wrote id's last version, on PG.
func endedTx(t *testing.T, d fx, id kernel.ExecID) string {
	t.Helper()
	var xid string
	err := d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return query.Of(tx).QueryRow(`SELECT xmin::text FROM execution_executions WHERE id = ?`, string(id)).Scan(&xid)
	})
	if err != nil {
		t.Fatal(err)
	}
	return xid
}

func stopRun(t *testing.T, d fx, lv level) {
	t.Helper()
	if err := d.Stores.EndRun(ctx, endPlan(t, d, lv.w.Ref.Run, lv.in.Lease, rundomain.Stopped())); err != nil {
		t.Fatal(err)
	}
}

func wantState(t *testing.T, d fx, id kernel.ExecID, s execdomain.State, r execdomain.CancelReason) *execdomain.Execution {
	t.Helper()
	e := execution(t, d, id)
	if e.State() != s && !(s == execdomain.StateEnded && e.IsEnded()) || r != "" && e.CancelReason() != r {
		t.Fatalf("%s = %s %s %+v, want %s %s", id, e.State(), e.CancelReason(), e.Outcome(), s, r)
	}
	return e
}

// TestStopRootEndsThreeForegroundLevels: a root run with a foreground
// sub-agent, which has one of its own, which runs a tool. Stopping the
// root writes the root only. Each run's end then ends its whole
// foreground subtree in its own end Tx: what its attempt drives (the
// tool) ends in that Tx, and a sub-agent, which its own work item drives,
// is stopped there so its holder ends it the same way. All three levels
// end stopped, the tool interrupted in its run's end Tx.
func TestStopRootEndsThreeForegroundLevels(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, in := claimed(t, d, "p3", time.Minute)
		p := level{w: w, in: in}
		c1 := delegate(t, d, &p, "c1")
		c2 := delegate(t, d, &c1, "c2")
		tool := adopted(t, d, &c2.w, 1)[0].Exec
		pe, c1e, c2e := kernel.ExecOf(p.w.Ref.Run), kernel.ExecOf(c1.w.Ref.Run), kernel.ExecOf(c2.w.Ref.Run)

		if _, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: pe, Reason: execdomain.UserStop}); err != nil {
			t.Fatal(err)
		}
		wantState(t, d, pe, execdomain.StateStopping, execdomain.UserStop)
		for _, id := range []kernel.ExecID{c1e, c2e, tool} {
			wantState(t, d, id, execdomain.StateLive, "")
		}
		stopRun(t, d, p)
		wantState(t, d, pe, execdomain.StateEnded, "")
		wantState(t, d, c1e, execdomain.StateStopping, execdomain.ParentCascade)
		wantState(t, d, c2e, execdomain.StateLive, "")
		stopRun(t, d, c1)
		wantState(t, d, c2e, execdomain.StateStopping, execdomain.ParentCascade)
		wantState(t, d, tool, execdomain.StateLive, "")
		stopRun(t, d, c2)
		for _, id := range []kernel.ExecID{pe, c1e, c2e} {
			if e := wantState(t, d, id, execdomain.StateEnded, ""); e.Outcome().Status != execdomain.Cancelled {
				t.Fatalf("%s outcome %+v, want stopped", id, e.Outcome())
			}
		}
		if e := wantState(t, d, tool, execdomain.StateEnded, ""); e.Outcome().Status != execdomain.Interrupted {
			t.Fatalf("tool outcome %+v, want interrupted", e.Outcome())
		}
		if d.DB.Engine() == store.EnginePG && endedTx(t, d, tool) != endedTx(t, d, c2e) {
			t.Fatal("the tool did not end in its run's end Tx")
		}
	})
}

// endBoth races the parent's stop with the child's own completed end. The
// child that loses to the stop reads its root stopping (ErrCanceled) and
// ends stopped, as its holder does.
func endBoth(t *testing.T, d fx, p, c level) {
	t.Helper()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, err := d.Exec.Cancel(ctx, execapp.CancelCmd{Owner: owner, ID: kernel.ExecOf(p.w.Ref.Run), Reason: execdomain.UserStop})
		if err == nil {
			err = d.Stores.EndRun(ctx, endPlan(t, d, p.w.Ref.Run, p.in.Lease, rundomain.Stopped()))
		}
		errs <- err
	}()
	go func() {
		defer wg.Done()
		err := d.Stores.EndRun(ctx, endPlan(t, d, c.w.Ref.Run, c.in.Lease, rundomain.Completed()))
		if errors.Is(err, runapp.ErrCanceled) {
			err = d.Stores.EndRun(ctx, endPlan(t, d, c.w.Ref.Run, c.in.Lease, rundomain.Stopped()))
		}
		errs <- err
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestParentStopRacesChildEnd (PG): a parent's stop and its foreground
// child's own end race 1000 times. Both lock the tree's root first, so no
// Tx deadlocks; the parent ends stopped, the child completed or stopped
// with it, each sealed once, and the child's result delivered at most once.
func TestParentStopRacesChildEnd(t *testing.T) {
	t.Parallel()
	withRedos(t, func(t *testing.T, d fx, redos *storetest.Redos) {
		if d.DB.Engine() != store.EnginePG {
			t.Skip("PG only: SQLite's one writer cannot deadlock")
		}
		before := redos.Counts().Deadlock
		const workers, per = 8, 125 // 1000 races, 8 trees in flight at once
		t.Run("races", func(t *testing.T) {
			for g := range workers {
				t.Run(fmt.Sprint(g), func(t *testing.T) {
					t.Parallel()
					for j := range per {
						raceStopWithChildEnd(t, d, g*per+j)
					}
				})
			}
		})
		if after := redos.Counts().Deadlock; after != before {
			t.Fatalf("%d deadlocks", after-before)
		}
	})
}

// raceStopWithChildEnd races the stop of a parent named for i with its
// foreground child's own end and checks both outcomes and seals.
func raceStopWithChildEnd(t *testing.T, d fx, i int) {
	t.Helper()
	w, in := claimed(t, d, fmt.Sprintf("rp%d", i), time.Minute)
	p := level{w: w, in: in}
	c := delegate(t, d, &p, fmt.Sprintf("rc%d", i))
	endBoth(t, d, p, c)
	pe, ce := kernel.ExecOf(p.w.Ref.Run), kernel.ExecOf(c.w.Ref.Run)
	if e := wantState(t, d, pe, execdomain.StateEnded, ""); e.Outcome().Status != execdomain.Cancelled {
		t.Fatalf("run %d: parent %+v, want stopped", i, e.Outcome())
	}
	e := wantState(t, d, ce, execdomain.StateEnded, "")
	if s := e.Outcome().Status; s != execdomain.Completed && s != execdomain.Cancelled {
		t.Fatalf("run %d: child %+v, want completed or stopped", i, e.Outcome())
	}
	// Stopped with its parent, its result goes nowhere and is
	// delivered at once; completed first, it waits for the parent.
	if s := e.Outcome().Status; s == execdomain.Cancelled && e.State() != execdomain.StateDelivered {
		t.Fatalf("run %d: stopped child %s, want delivered nowhere", i, e.State())
	}
	for _, lv := range []level{p, c} {
		if n := count(chunks(t, d, lv.w), execdomain.ChunkSeal); n != 1 {
			t.Fatalf("run %d: %s sealed %d times", i, lv.w.Ref.Run, n)
		}
	}
}
