package data_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// branchReader is what run reads a branch through.
type branchReader interface {
	Status(ctx context.Context, b kernel.BranchID) (domain.BranchStatus, error)
	Tail(ctx context.Context, b kernel.BranchID) (domain.Tail, error)
	Leaf(ctx context.Context, b kernel.BranchID) (kernel.NodeID, error)
	Dangling(ctx context.Context, b kernel.BranchID, run kernel.RunID) ([]kernel.Pos, error)
}

// testBranchReads: the Store and BranchReads bound to a Tx agree on a
// branch with one user message; after an incomplete answer and a hidden
// injection both report the answer as the tail.
func testBranchReads(t *testing.T, f *fixture) {
	ctx := context.Background()
	tree, root := f.tree("t"), f.branch("r")
	f.openRoot(t, tree, root)
	lease := f.acquire(t, root)
	u1 := f.node("u1")
	if _, err := f.append(root, 1, &lease, user(u1, "hi")); err != nil {
		t.Fatal(err)
	}
	both := func(fn func(name string, br branchReader)) {
		fn("Service", f.conv)
		if err := f.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
			fn("BranchReads", app.BranchReads{R: f.st.ReadBind(tx)})
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	both(func(name string, br branchReader) {
		if got, err := br.Status(ctx, root); err != nil || got != (domain.BranchStatus{Owner: "owner", Tree: tree}) {
			t.Errorf("%s Status = %+v, %v", name, got, err)
		}
		if tail, err := br.Tail(ctx, root); err != nil || tail != (domain.Tail{Role: wire.RoleUser}) {
			t.Errorf("%s Tail = %+v, %v", name, tail, err)
		}
		if leaf, err := br.Leaf(ctx, root); err != nil || leaf != u1 {
			t.Errorf("%s Leaf = %q, %v", name, leaf, err)
		}
		if ps, err := br.Dangling(ctx, root, "r"); err != nil || len(ps) != 0 {
			t.Errorf("%s Dangling = %v, %v", name, ps, err)
		}
	})
	if _, err := f.append(root, 2, &lease,
		wire.Node{ID: f.node("a1"), Role: wire.RoleAssistant, Incomplete: true, Parts: wire.Parts{wire.Text{Text: "ha"}}},
		wire.Node{ID: f.node("h1"), Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "reminder"}}}); err != nil {
		t.Fatal(err)
	}
	f.release(t, lease)
	both(func(name string, br branchReader) {
		want := domain.Tail{Role: wire.RoleAssistant, Incomplete: true}
		if tail, err := br.Tail(ctx, root); err != nil || !reflect.DeepEqual(tail, want) {
			t.Errorf("%s Tail after the answer = %+v, %v", name, tail, err)
		}
	})
}
