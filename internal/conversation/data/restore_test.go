package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// next is the number the allocator gives next, taken.
func (f *fixture) next(t *testing.T) int64 {
	t.Helper()
	var no int64
	f.do(t, func(r app.Repos) error {
		nos, err := r.Branches().NextNos(context.Background(), 1)
		if err == nil {
			no = nos[0]
		}
		return err
	})
	return no
}

// testRestoreTree: a tree restored as another system wrote it keeps its
// ids, message numbers and times on every branch; a branch forks a node of
// an earlier one or the tree's start; a compaction ends at the node named;
// a pin and the title are kept; the allocator moves past the numbers kept;
// the same tree again is refused; a receipt keeps its import key taken.
func testRestoreTree(t *testing.T, f *fixture) {
	ctx := context.Background()
	base := f.next(t) + 100
	u := app.NewRestore(f.deps(logicalclock.New(t0)), f.db.Process())
	if err := u.Reserve(ctx, base+50); err != nil {
		t.Fatal(err)
	}
	at := func(i int) time.Time { return t0.Add(-time.Duration(100-i) * time.Hour) }
	tree, main, alt, edit := f.tree("t"), f.branch("main"), f.branch("alt"), f.branch("edit")
	rt := app.RestoreTree{ID: tree, Owner: "owner", CreatedAt: at(0), Title: "Old title", Branches: []app.RestoreBranch{
		{ID: main, CreatedAt: at(0), Pinned: true, Entries: []app.RestoreEntry{
			{Node: user(f.node("u1"), "q1"), No: base + 1, At: at(1)},
			{Node: assistant(f.node("a1"), "a1"), No: base + 2, At: at(2)},
			{Node: user(f.node("u2"), "q2"), No: base + 3, At: at(3)},
			{UpTo: f.node("a1"), Summary: "they talked", At: at(3)},
			{Node: assistant(f.node("a2"), "a2"), No: base + 4, At: at(4)},
		}},
		{ID: alt, At: f.node("u1"), CreatedAt: at(5), Entries: []app.RestoreEntry{
			{Node: assistant(f.node("a1b"), "a1 again"), No: base + 6, At: at(6)},
		}},
		{ID: edit, CreatedAt: at(7), Entries: []app.RestoreEntry{{Node: user(f.node("u1c"), "q again"), At: at(8)}}},
	}}
	if err := u.Do(ctx, rt); err != nil {
		t.Fatal(err)
	}
	h, err := f.st.BranchRows(ctx, "owner", main)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Rows) != 4 || h.Rows[0].No != base+1 || h.Rows[3].No != base+4 || h.Rows[3].ParentNo != base+3 ||
		!h.Rows[1].At.Equal(at(2)) || h.ContextStart != base+3 {
		t.Fatalf("main rows %+v (context start %d)", h.Rows, h.ContextStart)
	}
	if s := h.Rows[1].Siblings; s == nil || s.Total != 2 || s.Options[1].Branch != alt {
		t.Fatalf("a1's siblings %+v", h.Rows[1].Siblings)
	}
	ha, _ := f.st.BranchRows(ctx, "owner", alt)
	if len(ha.Rows) != 2 || ha.Rows[1].No != base+6 || ha.Rows[1].ParentNo != base+1 {
		t.Fatalf("alt rows %+v", ha.Rows)
	}
	he, _ := f.st.BranchRows(ctx, "owner", edit)
	if len(he.Rows) != 1 || he.Rows[0].No <= base+50 || he.Rows[0].ParentNo != 0 || he.Rows[0].Siblings == nil {
		t.Fatalf("edit rows %+v", he.Rows)
	}
	var meta domain.BranchMeta
	f.do(t, func(r app.Repos) (err error) {
		meta, err = r.Metas().Get(ctx, main)
		return err
	})
	if !meta.Pinned() || meta.Title() == nil || meta.Title().Text != "Old title" {
		t.Fatalf("meta %+v", meta.Snapshot())
	}
	if n := f.next(t); n <= base+50 {
		t.Fatalf("the allocator gave %d, a number at or below the reserved %d", n, base+50)
	}
	if err := u.Do(ctx, rt); !errors.Is(err, app.ErrRestoreExists) {
		t.Fatalf("restoring the tree again: %v", err)
	}
	rc := domain.ImportReceipt{Key: domain.RestoreImportKey("src", f.id+"k", "v0:h"), Owner: "owner", Tree: tree, Branch: main,
		Nos: []int64{base + 1}}
	if err := u.Receipt(ctx, rc); err != nil {
		t.Fatal(err)
	}
	if err := u.Receipt(ctx, rc); !errors.Is(err, app.ErrRestoreExists) {
		t.Fatalf("the receipt again: %v", err)
	}
	res := f.importAs("owner", app.ImportItem{Key: f.id + "k", ImportContent: domain.ImportContent{Raw: encodeAll(t, user("x", "q1"))}})
	if !errors.Is(res.Err, domain.ErrImportKeyConflict) {
		t.Fatalf("an import under the restored key: %+v", res)
	}
}

// testRestoreHeld: what a restore would meet is the trees and the import
// receipts of every owner; deleting the tree drops its receipt but not the
// tree, whose id stays taken.
func testRestoreHeld(t *testing.T, f *fixture) {
	ctx := context.Background()
	u := app.NewRestore(f.deps(logicalclock.New(t0)), f.db.Process())
	held := func() int64 {
		t.Helper()
		n, err := u.Held(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	start := held()
	tree, main := f.tree("t"), f.branch("main")
	rt := app.RestoreTree{ID: tree, Owner: "owner", CreatedAt: t0, Branches: []app.RestoreBranch{
		{ID: main, CreatedAt: t0, Entries: []app.RestoreEntry{{Node: user(f.node("u1"), "q1"), At: t0}}}}}
	if err := u.Do(ctx, rt); err != nil {
		t.Fatal(err)
	}
	if got := held(); got != start+1 {
		t.Fatalf("held %d after a tree, want %d", got, start+1)
	}
	rc := domain.ImportReceipt{Key: domain.RestoreImportKey("src", f.id+"k", "v0:h"), Owner: "owner", Tree: tree, Branch: main}
	if err := u.Receipt(ctx, rc); err != nil {
		t.Fatal(err)
	}
	if got := held(); got != start+2 {
		t.Fatalf("held %d after a receipt, want %d", got, start+2)
	}
	f.deleteBranch(t, main)
	if got := held(); got != start+1 {
		t.Fatalf("held %d after the tree is deleted, want %d: its row stays, its receipt goes", got, start+1)
	}
}

// testRestoreOpenFork: a node closing a call left open takes a negative
// number below the next one, and the branch's tail is the old last
// message; a fork at an open point keeps the call open on the child; a
// tree without a title stays untitled, as the other system showed it.
func testRestoreOpenFork(t *testing.T, f *fixture) {
	ctx := context.Background()
	base := f.next(t) + 100
	u := app.NewRestore(f.deps(logicalclock.New(t0)), f.db.Process())
	call := wire.Node{ID: f.node("c"), Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "Read", Args: "{}"}}}
	result := func(id string) wire.Node {
		return wire.Node{ID: f.node(id), Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c1", Name: "Read",
			Status: wire.ToolInterrupted, Content: "aborted"}}}
	}
	main, child := f.branch("main"), f.branch("child")
	err := u.Do(ctx, app.RestoreTree{ID: f.tree("t"), Owner: "owner", CreatedAt: t0, Branches: []app.RestoreBranch{
		{ID: main, CreatedAt: t0, Entries: []app.RestoreEntry{
			{Node: user(f.node("u"), "q"), No: base + 1, At: t0},
			{Node: call, No: base + 2, At: t0},
			{Node: result("r"), No: -(base + 3), At: t0},
			{Node: user(f.node("u2"), "next"), No: base + 3, At: t0},
		}},
		{ID: child, At: f.node("c"), CreatedAt: t0, Entries: []app.RestoreEntry{
			{Node: result("rc"), No: -(base + 4), At: t0},
			{Node: user(f.node("u3"), "other"), No: base + 4, At: t0},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	h, err := f.st.BranchRows(ctx, "owner", main)
	if err != nil || len(h.Rows) != 4 || h.Rows[2].No != -(base+3) || h.Rows[3].ParentNo != -(base+3) {
		t.Fatalf("main %+v, %v", h.Rows, err)
	}
	var meta domain.BranchMeta
	f.do(t, func(r app.Repos) (err error) {
		meta, err = r.Metas().Get(ctx, main)
		return err
	})
	if meta.Title() != nil {
		t.Fatalf("a tree the other system left untitled is titled %+v", meta.Title())
	}
	hc, err := f.st.BranchRows(ctx, "owner", child)
	if err != nil || len(hc.Rows) != 4 || hc.Rows[2].Node.ID != f.node("rc") {
		t.Fatalf("child %+v, %v", hc.Rows, err)
	}
}
