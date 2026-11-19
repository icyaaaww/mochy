package data_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// testForegroundTree: one query returns the descendants reached over
// foreground edges, parents before children; a background child and what
// lies below it are not reached.
func testForegroundTree(t *testing.T, e *env) {
	root, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	rx, _ := get(t, e, root)
	child := func(parent kernel.ExecID, d domain.Delivery) kernel.ExecID {
		id := newID("c")
		cmd := app.StartCmd{ID: id, Kind: domain.KindTool, Parent: parent, Delivery: d,
			Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun}
		if d == domain.Background {
			cmd.Work = workdomain.ItemID(newID("w"))
		}
		_, _, err := e.svc.Start(bg, cmd)
		must(t, "start child", err)
		return id
	}
	c1 := child(root, domain.Foreground)
	g1 := child(c1, domain.Foreground)
	b1 := child(root, domain.Background)
	child(b1, domain.Foreground)
	var nodes []app.TreeNode
	must(t, "tree", do(t, e, func(u app.Unit) error {
		var err error
		nodes, err = u.Executions().ForegroundTree(bg, root)
		return err
	}))
	if len(nodes) != 2 || nodes[0].Exec.ID() != c1 || nodes[1].Exec.ID() != g1 {
		ids := make([]kernel.ExecID, len(nodes))
		for i, n := range nodes {
			ids[i] = n.Exec.ID()
		}
		t.Fatalf("tree %v, want [%s %s]", ids, c1, g1)
	}
	if _, v := get(t, e, g1); nodes[1].Version != v {
		t.Fatalf("version %d, want %d", nodes[1].Version, v)
	}
}

// testLockRoots: an empty list and an unknown id lock nothing; on PG a
// Tx that locks a tree's root through any member waits for another that
// holds it.
func testLockRoots(t *testing.T, e *env) {
	root, _ := startRoot(t, e, domain.KindRun, workdomain.ItemID(newID("w")))
	rx, _ := get(t, e, root)
	tool := newID("t")
	_, _, err := e.svc.Start(bg, app.StartCmd{ID: tool, Kind: domain.KindTool, Parent: root, Delivery: domain.Foreground,
		Owner: "o1", Branch: rx.Placement().Branch, RootRun: rx.Placement().RootRun})
	must(t, "start tool", err)
	must(t, "empty and unknown", do(t, e, func(u app.Unit) error {
		if err := e.svc.LockRoots(bg, u); err != nil {
			return err
		}
		return e.svc.LockRoots(bg, u, "absent")
	}))
	if e.db.Engine() != store.EnginePG {
		return
	}
	locked, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- e.db.InTx(bg, func(ctx context.Context, tx store.Tx) error {
			if err := e.svc.LockRoots(ctx, e.st.Bind(tx), root); err != nil {
				return err
			}
			close(locked)
			<-release
			return nil
		})
	}()
	<-locked
	var released atomic.Bool
	waiter := make(chan error, 1)
	go func() {
		err := e.db.InTx(lockWaits.Watch(bg), func(ctx context.Context, tx store.Tx) error {
			return e.svc.LockRoots(ctx, e.st.Bind(tx), tool)
		})
		if err == nil && !released.Load() {
			err = errors.New("locking through the tool returned while the root's holder still held the lock")
		}
		waiter <- err
	}()
	lockWaits.Await(t, 1) // the tool's Tx is blocked on the root's row
	released.Store(true)
	close(release)
	must(t, "holder", <-done)
	must(t, "locking through the tool", <-waiter)
}

// testLiveBranchRuns climbs parent edges from live or stopping executions of
// the owner, returning only run executions on the requested branches.
func testLiveBranchRuns(t *testing.T, e *env) {
	b1 := kernel.BranchID("b-" + string(newID("br")))
	bSub := kernel.BranchID("b-" + string(newID("sub")))
	bOther := kernel.BranchID("b-" + string(newID("other")))
	startRun := func(owner kernel.OwnerID, b kernel.BranchID, parent kernel.ExecID, rootRun kernel.RunID, d domain.Delivery) kernel.ExecID {
		id := newID("r")
		if rootRun == "" {
			rootRun = kernel.RunID("rr-" + id)
		}
		_, _, err := e.svc.Start(bg, app.StartCmd{
			ID: id, Kind: domain.KindRun, Parent: parent, Delivery: d,
			Work: workdomain.ItemID(newID("w")), Owner: owner, Branch: b, RootRun: rootRun,
		})
		must(t, "start run", err)
		return id
	}
	endRun := func(id kernel.ExecID, key string) {
		must(t, "end run", do(t, e, func(u app.Unit) error {
			l, err := e.hold(t, key, u)
			if err != nil {
				return err
			}
			if err := e.svc.EndTree(bg, u, id, l, domain.Outcome{Status: domain.Completed}, domain.ResultRef{}); err != nil {
				return err
			}
			return e.db.Leases().Release(u.Tx(), l)
		}))
	}
	startBgTool := func(owner kernel.OwnerID, b kernel.BranchID, parent kernel.ExecID, rootRun kernel.RunID) kernel.ExecID {
		id := newID("bg")
		_, _, err := e.svc.Start(bg, app.StartCmd{
			ID: id, Kind: domain.KindTool, Parent: parent, Delivery: domain.Background,
			Work: workdomain.ItemID(newID("w")), Owner: owner, Branch: b, RootRun: rootRun,
		})
		must(t, "start bg tool", err)
		return id
	}

	// Earlier ended run on b1 with a live background command.
	rOld := startRun("o1", b1, "", "", domain.Foreground)
	rxOld, _ := get(t, e, rOld)
	startBgTool("o1", b1, rOld, rxOld.Placement().RootRun)
	endRun(rOld, kernel.WriterKey(b1))

	// Earlier ended run on b1 whose independent-tree sub-agent also ended
	// after leaving a live background command.
	rSubParent := startRun("o1", b1, "", "", domain.Foreground)
	rxSubParent, _ := get(t, e, rSubParent)
	sub := startRun("o1", bSub, rSubParent, rxSubParent.Placement().RootRun, domain.Background)
	startBgTool("o1", bSub, sub, rxSubParent.Placement().RootRun)
	endRun(sub, kernel.WriterKey(bSub))
	endRun(rSubParent, kernel.WriterKey(b1))

	// Ended run on b1 with no live descendants.
	rDone := startRun("o1", b1, "", "", domain.Foreground)
	endRun(rDone, kernel.WriterKey(b1))

	// Active run on b1 with foreground tool and question children (neither
	// child may appear in the run root list).
	rLive := startRun("o1", b1, "", "", domain.Foreground)
	rxLive, _ := get(t, e, rLive)
	_, _, err := e.svc.Start(bg, app.StartCmd{
		ID: newID("fg"), Kind: domain.KindTool, Parent: rLive, Delivery: domain.Foreground,
		Owner: "o1", Branch: b1, RootRun: rxLive.Placement().RootRun,
	})
	must(t, "start fg tool", err)
	_, _, err = e.svc.Start(bg, app.StartCmd{
		ID: newID("q"), Kind: domain.KindQuestion, Parent: rLive, Delivery: domain.Foreground,
		Owner: "o1", Branch: b1, RootRun: rxLive.Placement().RootRun,
	})
	must(t, "start question", err)

	// Other branch and other owner must be ignored.
	startRun("o1", bOther, "", "", domain.Foreground)
	startRun("o2", kernel.BranchID("b-"+string(newID("o2"))), "", "", domain.Foreground)
	if other, err := e.svc.LiveBranchRuns(bg, "o2", []kernel.BranchID{b1}); err != nil || len(other) != 0 {
		t.Fatalf("other owner LiveBranchRuns = %v, %v; want empty", other, err)
	}

	want := []kernel.ExecID{rLive, rOld, rSubParent}
	slices.Sort(want)

	got, err := e.svc.LiveBranchRuns(bg, "o1", []kernel.BranchID{b1})
	must(t, "LiveBranchRuns", err)
	if !slices.Equal(got, want) {
		t.Fatalf("LiveBranchRuns = %v, want %v", got, want)
	}
	var gotIn []kernel.ExecID
	must(t, "LiveBranchRunsIn", do(t, e, func(u app.Unit) error {
		var err error
		gotIn, err = e.svc.LiveBranchRunsIn(bg, u, "o1", []kernel.BranchID{b1})
		return err
	}))
	if !slices.Equal(gotIn, want) {
		t.Fatalf("LiveBranchRunsIn = %v, want %v", gotIn, want)
	}
}
