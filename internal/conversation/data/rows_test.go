package data_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// testNosIncrease: message numbers are unique and strictly increase along
// each branch while two branches commit in parallel, and every number of
// a commit that finished before another started is smaller.
func testNosIncrease(t *testing.T, f *fixture) {
	root, child := f.branch("a"), f.branch("b")
	f.openRoot(t, f.tree("t"), root)
	la := f.acquire(t, root)
	if _, err := f.append(root, 1, &la, user(f.node("u0"), "start")); err != nil {
		t.Fatal(err)
	}
	f.fork(t, root, f.node("u0"), child)
	lb := f.acquire(t, child)
	const n = 10
	var wg sync.WaitGroup
	for _, w := range []struct {
		b     kernel.BranchID
		lease kernel.LeaseRef
		head  kernel.Seq
	}{{root, la, 2}, {child, lb, 1}} {
		wg.Go(func() {
			for i := range kernel.Seq(n) {
				id := kernel.NodeID(fmt.Sprintf("%s-n%d", w.b, i))
				if _, err := f.append(w.b, w.head+2*i, &w.lease, user(id, "x"), assistant(id+"a", "y")); err != nil {
					t.Errorf("%s at %d: %v", w.b, w.head+2*i, err)
					return
				}
			}
		})
	}
	wg.Wait()
	seen := map[int64]bool{}
	var maxNo int64
	for _, b := range []kernel.BranchID{root, child} {
		var last int64
		for _, nd := range f.fold(t, b).Entries {
			if nd.Ref.Branch == b && nd.No <= last {
				t.Errorf("%s: No %d after %d", b, nd.No, last)
			}
			if nd.Ref.Branch == b {
				if seen[nd.No] {
					t.Errorf("No %d given twice", nd.No)
				}
				seen[nd.No], last = true, nd.No
			}
			maxNo = max(maxNo, nd.No)
		}
	}
	if len(seen) != 4*n+1 {
		t.Errorf("%d numbers, want %d", len(seen), 4*n+1)
	}
	after := f.node("after")
	if _, err := f.append(root, 2+2*n, &la, user(after, "z")); err != nil {
		t.Fatal(err)
	}
	if v := f.fold(t, root); v.Entries[len(v.Entries)-1].No <= maxNo {
		t.Errorf("a later commit got No %d, not above %d", v.Entries[len(v.Entries)-1].No, maxNo)
	}
}

// testGenesisFork: a fork at the genesis creates a sibling root user; both
// first users show <1/2> and BranchForked has AtNo 0.
func testGenesisFork(t *testing.T, f *fixture) {
	tree, root, edit := f.tree("t"), f.branch("r"), f.branch("e")
	f.openRoot(t, tree, root)
	lr := f.acquire(t, root)
	if _, err := f.append(root, 1, &lr, user(f.node("first"), "first"), assistant(f.node("a1"), "ok")); err != nil {
		t.Fatal(err)
	}
	var fact wire.BranchForked
	f.do(t, func(r app.Repos) (err error) {
		fact, _, err = app.NewForkBranch().Do(context.Background(), r, app.ForkInput{Owner: "owner", Parent: root,
			FromRoot: true, Kind: wire.BranchUser, Child: edit, Run: "run", Time: t0})
		return err
	})
	if fact.At != (wire.NodeRef{Branch: root, Seq: 1}) || fact.AtNo != 0 {
		t.Errorf("fact = %+v", fact)
	}
	le := f.acquire(t, edit)
	if _, err := f.append(edit, 1, &le, user(f.node("edited"), "edited")); err != nil {
		t.Fatal(err)
	}
	rows, err := f.st.TreeRows(context.Background(), "owner", tree)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[kernel.NodeID]domain.Row{}
	for _, r := range rows {
		byID[r.Node.ID] = r
	}
	for _, id := range []kernel.NodeID{f.node("first"), f.node("edited")} {
		if r := byID[id]; r.Siblings == nil || r.Siblings.Total != 2 || r.ParentNo != 0 || !r.StartsBranch {
			t.Errorf("%s: %+v", id, r)
		}
	}
	if v := f.fold(t, edit); len(v.Entries) != 1 || v.Entries[0].Entry.(wire.Node).ID != f.node("edited") {
		t.Errorf("edit path = %+v", v.Entries)
	}
	if byID[f.node("edited")].Branch != edit || byID[f.node("a1")].ParentNo != byID[f.node("first")].No {
		t.Errorf("rows = %+v", byID)
	}
}

// testHistoryRows (conversation row 23, commits-1#49): every history row
// carries its No, parent No and a non-zero write time near now.
func testHistoryRows(t *testing.T, f *fixture) {
	tree, root := f.tree("t"), f.branch("r")
	f.openRoot(t, tree, root)
	before := time.Now().Add(-time.Minute)
	l := f.acquire(t, root)
	if _, err := f.append(root, 1, &l, user(f.node("u1"), "q"), assistant(f.node("a1"), "a")); err != nil {
		t.Fatal(err)
	}
	h, err := f.st.BranchRows(context.Background(), "owner", root)
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Rows) != 2 || h.Rows[1].ParentNo != h.Rows[0].No || h.Rows[0].No == 0 || h.ContextStart != 0 {
		t.Fatalf("history = %+v", h)
	}
	for _, r := range h.Rows {
		if r.At.Before(before) || r.At.After(time.Now().Add(time.Minute)) {
			t.Errorf("%s: created_at %v, want near now", r.Node.ID, r.At)
		}
	}
	if _, err := f.st.BranchRows(context.Background(), "intruder", root); !errors.Is(err, domain.ErrTreeNotFound) {
		t.Errorf("other owner: %v", err)
	}
}

// testLeafAndTitle: leaf resolution and the auto title on the store.
func testLeafAndTitle(t *testing.T, f *fixture) {
	tree, main, grown := f.tree("t"), f.branch("main"), f.branch("grown")
	f.openRoot(t, tree, main)
	lm := f.acquire(t, main)
	if _, err := f.append(main, 1, &lm, user(f.node("q"), "一二三四五六七八九十一二三四五六"), assistant(f.node("a"), "a")); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if leaf, err := f.st.BranchLeaf(ctx, "owner", main, nil); err != nil || leaf != main {
		t.Errorf("leaf(main) alone = %q, %v", leaf, err)
	}
	f.fork(t, main, f.node("a"), grown)
	if leaf, _ := f.st.BranchLeaf(ctx, "owner", main, nil); leaf != main {
		t.Errorf("an idle empty fork moved the leaf to %q", leaf)
	}
	lg := f.acquire(t, grown)
	if _, err := f.append(grown, 1, &lg, user(f.node("g1"), "next")); err != nil {
		t.Fatal(err)
	}
	if leaf, err := f.st.BranchLeaf(ctx, "owner", main, nil); err != nil || leaf != grown {
		t.Errorf("leaf(main) = %q, %v; want %q", leaf, err, grown)
	}
	if _, err := f.st.BranchLeaf(ctx, "owner", kernel.BranchID(tree), nil); !errors.Is(err, domain.ErrBranchNotFound) {
		t.Errorf("leaf(tree id) = %v", err)
	}
	for _, b := range []kernel.BranchID{main, grown} {
		var m domain.BranchMeta
		f.do(t, func(r app.Repos) (err error) {
			m, err = r.Metas().Get(ctx, b)
			return err
		})
		want := domain.Title{Text: "一二三四五六七八九十一二三四五...", Source: wire.TitleAuto}
		if got := m.Title(); got == nil || *got != want {
			t.Errorf("%s title = %+v, want %+v", b, got, want)
		}
	}
}
