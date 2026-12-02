package data_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

func calls(id kernel.NodeID, run kernel.RunID, ids ...string) wire.Node {
	n := wire.Node{ID: id, Role: wire.RoleAssistant, Origin: wire.Origin{Run: run}}
	for _, c := range ids {
		n.Parts = append(n.Parts, wire.ToolCall{CallID: c, Name: "Read", Args: "{}"})
	}
	return n
}

func results(id kernel.NodeID, run kernel.RunID, ids ...string) wire.Node {
	n := wire.Node{ID: id, Role: wire.RoleTool, Origin: wire.Origin{Run: run}}
	for _, c := range ids {
		n.Parts = append(n.Parts, wire.ToolResult{CallID: c, Name: "Read", Status: wire.ToolOK, Content: "x"})
	}
	return n
}

// readsFixture writes, on a root of run "r": u1(2) a0(3, call c0) t0(4,
// settles c0) u2(5) segment through t0(6) a1(7, calls c1 c2) t1(8, settles c1).
func readsFixture(t *testing.T, f *fixture) kernel.BranchID {
	t.Helper()
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	ref := func(s kernel.Seq) wire.NodeRef { return wire.NodeRef{Branch: root, Seq: s} }
	if _, err := f.append(root, 1, &lease,
		user(f.node("u1"), "a"), calls(f.node("a0"), "r", "c0"), results(f.node("t0"), "r", "c0"), user(f.node("u2"), "b"),
		wire.Segment{UpTo: ref(4), Summary: "sum"},
		calls(f.node("a1"), "r", "c1", "c2"), results(f.node("t1"), "r", "c1"),
	); err != nil {
		t.Fatal(err)
	}
	f.release(t, lease)
	return root
}

// testDangling: only run r's unanswered calls come back, with Index the
// call's ordinal in its node (the Pos the loop's CallKey.Pos derives
// exec ids from).
func testDangling(t *testing.T, f *fixture) {
	ctx := context.Background()
	root := readsFixture(t, f)
	got, err := f.conv.Dangling(ctx, root, "r")
	if err != nil {
		t.Fatal(err)
	}
	want := []kernel.Pos{{Path: string(f.node("a1")), Index: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Dangling(r) = %v, want %v", got, want)
	}
	if other, err := f.conv.Dangling(ctx, root, "other"); err != nil || len(other) != 0 {
		t.Errorf("Dangling(other) = %v, %v", other, err)
	}
}

// testDanglingOrder: several open calls of one node come back by ordinal.
func testDanglingOrder(t *testing.T, f *fixture) {
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	if _, err := f.append(root, 1, &lease, user(f.node("u1"), "a"), calls(f.node("a1"), "r", "z", "a", "m")); err != nil {
		t.Fatal(err)
	}
	got, err := f.conv.Dangling(context.Background(), root, "r")
	if err != nil {
		t.Fatal(err)
	}
	p := string(f.node("a1"))
	if want := []kernel.Pos{{Path: p, Index: 0}, {Path: p, Index: 1}, {Path: p, Index: 2}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Dangling = %v, want %v", got, want)
	}
}

// testLeaf: the leaf follows each append.
func testLeaf(t *testing.T, f *fixture) {
	ctx := context.Background()
	root := f.branch("r")
	f.openRoot(t, f.tree("t"), root)
	lease := f.acquire(t, root)
	if leaf, err := f.conv.Leaf(ctx, root); err != nil || leaf != "" {
		t.Fatalf("Leaf of a new root = %q, %v", leaf, err)
	}
	head, err := f.appendMessages(f.st, root, 1, &lease, msg.Node{ID: f.node("u1"), Msg: &msg.Message{Role: "user", Content: "a"}})
	if err != nil {
		t.Fatal(err)
	}
	if leaf, err := f.conv.Leaf(ctx, root); err != nil || leaf != f.node("u1") {
		t.Fatalf("Leaf = %q, %v, want u1", leaf, err)
	}
	if _, err := f.appendMessages(f.st, root, head, &lease, msg.Node{ID: f.node("a1"), Msg: &msg.Message{Role: "assistant", Content: "b"}}); err != nil {
		t.Fatal(err)
	}
	if leaf, err := f.conv.Leaf(ctx, root); err != nil || leaf != f.node("a1") {
		t.Fatalf("Leaf = %q, %v, want a1", leaf, err)
	}
}

// testHistorySegments: ReadMessages resolves the segment in effect's end
// to the entry on the timeline it names.
func testHistorySegments(t *testing.T, f *fixture) {
	root := readsFixture(t, f)
	h, err := f.conv.ReadMessages(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	var upTo wire.NodeRef
	for _, e := range h.View.Entries {
		if n, ok := e.Entry.(wire.Node); ok && n.ID == f.node("t0") {
			upTo = e.Ref
		}
	}
	want := &domain.SegmentView{ID: string(root) + ":6", UpTo: upTo, Summary: "sum"}
	if !reflect.DeepEqual(h.Segment, want) {
		t.Fatalf("Segment = %+v, want %+v", h.Segment, want)
	}
}

// testStatus: a live branch reports its tree; a deleted parent kept for
// its child reports deleted; a purged branch is ErrBranchDeleted.
func testStatus(t *testing.T, f *fixture) {
	ctx := context.Background()
	tree, root, child := f.tree("t"), f.branch("r"), f.branch("c")
	f.openRoot(t, tree, root)
	lr := f.acquire(t, root)
	if _, err := f.append(root, 1, &lr, user(f.node("u1"), "a")); err != nil {
		t.Fatal(err)
	}
	f.release(t, lr)
	f.fork(t, root, f.node("u1"), child)
	if got, err := f.conv.Status(ctx, root); err != nil || got != (domain.BranchStatus{Owner: "owner", Tree: tree}) {
		t.Fatalf("Status(live) = %+v, %v", got, err)
	}
	f.deleteBranch(t, root)
	if got, err := f.conv.Status(ctx, root); err != nil || got != (domain.BranchStatus{Owner: "owner", Tree: tree, Deleted: true}) {
		t.Fatalf("Status(deleted parent) = %+v, %v", got, err)
	}
	if _, err := f.conv.Status(ctx, f.branch("none")); !errors.Is(err, domain.ErrBranchDeleted) {
		t.Fatalf("Status(missing) = %v, want ErrBranchDeleted", err)
	}
}

// testRange: the owner gets ReadMessages' nodes in order; another owner
// gets a not-found error and nothing else.
func testRange(t *testing.T, f *fixture) {
	ctx := context.Background()
	root := readsFixture(t, f)
	h, err := f.conv.ReadMessages(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	var got, want []wire.Node
	for n, err := range f.conv.Range(ctx, "owner", root) {
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	for _, n := range h.View.Entries {
		want = append(want, n.Entry.(wire.Node))
	}
	if len(want) == 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("Range yielded %d nodes, want the %d of ReadMessages", len(got), len(want))
	}
	var errs []error
	for n, err := range f.conv.Range(ctx, "intruder", root) {
		if n.ID != "" {
			t.Error("Range yielded a node to a foreign owner")
		}
		errs = append(errs, err)
	}
	if len(errs) != 1 || !errors.Is(errs[0], domain.ErrTreeNotFound) {
		t.Fatalf("Range(foreign) errors = %v, want one ErrTreeNotFound", errs)
	}
}

// testReadsInTx: the read functions over Bind(tx) inside InTx agree with
// the Store's snapshot reads.
func testReadsInTx(t *testing.T, f *fixture) {
	ctx := context.Background()
	root := readsFixture(t, f)
	st, err := f.conv.Status(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := f.conv.Leaf(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	dangling, err := f.conv.Dangling(ctx, root, "r")
	if err != nil {
		t.Fatal(err)
	}
	h, err := f.conv.ReadMessages(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		r := f.st.Bind(tx, f.rec)
		if got, err := app.BranchStatusOf(ctx, r, root); err != nil || got != st {
			t.Errorf("BranchStatusOf in tx = %+v, %v, want %+v", got, err, st)
		}
		if gl, err := app.LeafOf(ctx, r, root); err != nil || gl != leaf {
			t.Errorf("LeafOf in tx = %q, %v, want %q", gl, err, leaf)
		}
		if gp, err := app.DanglingOf(ctx, r, root, "r"); err != nil || !reflect.DeepEqual(gp, dangling) {
			t.Errorf("DanglingOf in tx = %v, %v, want %v", gp, err, dangling)
		}
		v, err := app.NewFoldBranch(r.Branches()).Do(ctx, root)
		if err != nil {
			return err
		}
		if gs := app.SegmentOf(v); !reflect.DeepEqual(gs, h.Segment) {
			t.Errorf("SegmentOf in tx = %+v, want %+v", gs, h.Segment)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
