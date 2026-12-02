package data_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// testOpenRootReplay: a replayed admission finds the stream, writes
// nothing and leaves the Tx usable for the rest of the admission.
func testOpenRootReplay(t *testing.T, f *fixture) {
	tree, root := f.tree("t"), f.branch("r")
	f.openRoot(t, tree, root)
	lease := f.acquire(t, root)
	f.do(t, func(r app.Repos) error {
		if err := app.NewOpenRoot().Do(context.Background(), r, "owner", tree, root, t0); err != nil {
			return err
		}
		_, _, err := app.NewAppendEntries().Do(context.Background(), r, root, 1, &lease, []wire.Entry{user(f.node("u1"), "hi")})
		return err
	})
	if v := f.fold(t, root); v.Head != 2 || len(v.Entries) != 1 {
		t.Fatalf("after replay: head %d, %d nodes; want 2, 1", v.Head, len(v.Entries))
	}
}

// testFencedAppend: only the current gen of WriterKey(branch) appends, at
// the head; every rejection leaves the log as it was.
func testFencedAppend(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	old := f.acquire(t, root)
	if _, err := f.append(root, 1, &old, user(f.node("u1"), "a")); err != nil {
		t.Fatal(err)
	}
	f.release(t, old)
	cur := f.acquire(t, root)
	other := kernel.LeaseRef{Key: kernel.WriterKey("elsewhere"), Gen: cur.Gen}
	for _, c := range []struct {
		name     string
		expected kernel.Seq
		lease    *kernel.LeaseRef
		want     error
	}{
		{"old gen", 2, &old, store.ErrLeaseLost},
		{"stale seq", 1, &cur, domain.ErrSeqConflict},
		{"no lease", 2, nil, domain.ErrLeaseRequired},
		{"other key", 2, &other, domain.ErrLeaseMismatch},
	} {
		if _, err := f.append(root, c.expected, c.lease, user(f.node("x-"+c.name), "x")); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
	head, err := f.append(root, 2, &cur, assistant(f.node("a1"), "b"))
	if err != nil || head != 3 {
		t.Fatalf("append with the current gen: head %d, %v", head, err)
	}
	if v := f.fold(t, root); len(v.Entries) != 2 || v.Entries[1].Entry.(wire.Node).ID != f.node("a1") {
		t.Fatalf("log = %+v, want u1, a1", v.Entries)
	}
}

func (f *fixture) fork(t *testing.T, parent kernel.BranchID, at kernel.NodeID, child kernel.BranchID) {
	t.Helper()
	f.do(t, func(r app.Repos) error {
		_, _, err := app.NewForkBranch().Do(context.Background(), r, app.ForkInput{Owner: "owner",
			Parent: parent, At: at, Kind: wire.BranchUser, Child: child, Run: "run", Time: t0})
		return err
	})
}

// testConcurrentBranches (S6): two branches of one tree append at once
// under their own writer keys without conflicting.
func testConcurrentBranches(t *testing.T, f *fixture) {
	root, child := f.branch("a"), f.branch("b")
	f.openRoot(t, f.tree("t"), root)
	la := f.acquire(t, root)
	if _, err := f.append(root, 1, &la, user(f.node("u0"), "start")); err != nil {
		t.Fatal(err)
	}
	f.fork(t, root, f.node("u0"), child)
	lb := f.acquire(t, child)
	const n = 15
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, w := range []struct {
		b     kernel.BranchID
		lease kernel.LeaseRef
		head  kernel.Seq
	}{{root, la, 2}, {child, lb, 1}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range kernel.Seq(n) {
				id := kernel.NodeID(fmt.Sprintf("%s-n%d", w.b, i))
				if _, err := f.append(w.b, w.head+i, &w.lease, user(id, "x")); err != nil {
					errs <- fmt.Errorf("%s at %d: %w", w.b, w.head+i, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if v := f.fold(t, root); v.Head != 2+n || len(v.Entries) != 1+n {
		t.Errorf("root: head %d, %d nodes", v.Head, len(v.Entries))
	}
	if v := f.fold(t, child); v.Head != 1+n || len(v.Entries) != 1+n || v.Entries[0].Entry.(wire.Node).ID != f.node("u0") {
		t.Errorf("child: head %d, %d nodes", v.Head, len(v.Entries))
	}
}

// testForkDuringRun: forking a branch whose run holds its lease and has a
// call open does not disturb the run's next append.
func testForkDuringRun(t *testing.T, f *fixture) {
	root, child := f.branch("r"), f.branch("c")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	call := wire.Node{ID: f.node("a1"), Role: wire.RoleAssistant, Origin: wire.Origin{Run: "run"},
		Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "Read", Args: "{}"}}}
	if _, err := f.append(root, 1, &lease, user(f.node("u1"), "go"), call); err != nil {
		t.Fatal(err)
	}
	f.fork(t, root, f.node("u1"), child)
	res := wire.Node{ID: f.node("t1"), Role: wire.RoleTool, Origin: wire.Origin{Run: "run"},
		Parts: wire.Parts{wire.ToolResult{CallID: "c1", Name: "Read", Status: wire.ToolOK, Content: "ok"}}}
	if head, err := f.append(root, 3, &lease, res); err != nil || head != 4 {
		t.Fatalf("append after fork: head %d, %v", head, err)
	}
	if v := f.fold(t, root); len(v.OpenCalls) != 0 || v.LastClosed.Seq != 4 {
		t.Fatalf("root after result: %+v", v)
	}
	if v := f.fold(t, child); v.Head != 1 || len(v.Entries) != 1 {
		t.Fatalf("child: head %d, %d nodes", v.Head, len(v.Entries))
	}
}
