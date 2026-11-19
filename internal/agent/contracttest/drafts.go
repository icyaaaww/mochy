package contracttest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var userBase = domain.PresetRef{Kind: domain.RefUser, ID: "base", Version: 3}

func startDraft(t *testing.T, owner kernel.OwnerID, tree kernel.TreeID, s domain.Spec) domain.Draft {
	t.Helper()
	d, _, err := domain.StartDraft(owner, tree, userBase, s)
	if err != nil {
		t.Fatalf("StartDraft: %v", err)
	}
	return d
}

func do(p Ports, fn func(app.Repos) error) error { return doCtx(context.Background(), p, fn) }

// doCtx runs fn in one Tx of p.Tx with the Repos Bind gives it.
func doCtx(ctx context.Context, p Ports, fn func(app.Repos) error) error {
	return p.Tx.InTx(ctx, func(_ context.Context, tx store.Tx) error { return fn(p.Bind(tx)) })
}

func getDraft(t *testing.T, p Ports, owner kernel.OwnerID, tree kernel.TreeID) *domain.Draft {
	t.Helper()
	var d *domain.Draft
	must(t, "Drafts.Get", do(p, func(r app.Repos) error {
		var err error
		d, err = r.Drafts.Get(owner, tree)
		return err
	}))
	return d
}

func saveDraft(p Ports, d domain.Draft, expected int64) error {
	return do(p, func(r app.Repos) error { return r.Drafts.Save(d, expected) })
}

// draftCreateEdit: Save at 0 creates only if absent; later Saves are a
// version CAS; every field, the base included, round-trips.
func draftCreateEdit(t *testing.T, p Ports) {
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	if d := getDraft(t, p, owner, tree); d != nil {
		t.Fatalf("Get absent = %+v, want nil", d.Snapshot())
	}
	v1 := startDraft(t, owner, tree, agentSpec("Draft"))
	must(t, "create", saveDraft(p, v1, 0))
	wantErr(t, "second create", saveDraft(p, v1, 0), domain.ErrConflict)
	if got := getDraft(t, p, owner, tree); got == nil || !reflect.DeepEqual(got.Snapshot(), v1.Snapshot()) {
		t.Fatalf("Get = %v, want %+v", got, v1.Snapshot())
	}
	v2, _, err := v1.Edit(chatSpec("Edited"))
	must(t, "Edit", err)
	must(t, "edit", saveDraft(p, v2, 1))
	wantErr(t, "stale edit", saveDraft(p, v2, 1), domain.ErrConflict)
	if got := getDraft(t, p, owner, tree); got == nil || !reflect.DeepEqual(got.Snapshot(), v2.Snapshot()) {
		t.Fatalf("Get after edit = %v, want %+v", got, v2.Snapshot())
	}
	other := startDraft(t, owner, treeOf(t, "none"), agentSpec("X"))
	next, _, err := other.Edit(agentSpec("Y"))
	must(t, "Edit", err)
	wantErr(t, "edit of a missing draft", saveDraft(p, next, 1), domain.ErrDraftNotFound)
	if d := getDraft(t, p, ownerOf(t, "x"), tree); d != nil {
		t.Fatal("draft visible to another owner")
	}
}

// draftDelete: a version CAS; a missing draft is ErrDraftNotFound.
func draftDelete(t *testing.T, p Ports) {
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	must(t, "create", saveDraft(p, startDraft(t, owner, tree, agentSpec("D")), 0))
	del := func(v int64) error {
		return do(p, func(r app.Repos) error { return r.Drafts.Delete(owner, tree, v) })
	}
	wantErr(t, "stale Delete", del(2), domain.ErrConflict)
	must(t, "Delete", del(1))
	if d := getDraft(t, p, owner, tree); d != nil {
		t.Fatal("draft still there after Delete")
	}
	wantErr(t, "Delete again", del(1), domain.ErrDraftNotFound)
}

// draftRollback: an error from fn rolls back the writes before it.
func draftRollback(t *testing.T, p Ports) {
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	boom := errors.New("boom")
	err := do(p, func(r app.Repos) error {
		if err := r.Drafts.Save(startDraft(t, owner, tree, agentSpec("D")), 0); err != nil {
			return err
		}
		return boom
	})
	wantErr(t, "Do", err, boom)
	if d := getDraft(t, p, owner, tree); d != nil {
		t.Fatal("rolled-back draft is visible")
	}
}

// draftNestedTx: a draft Tx inside a transaction fails with ErrNestedTx.
func draftNestedTx(t *testing.T, p Ports) {
	err := p.Tx.InTx(context.Background(), func(ctx context.Context, _ store.Tx) error {
		return doCtx(ctx, p, func(app.Repos) error { return nil })
	})
	wantErr(t, "nested Do", err, store.ErrNestedTx)
}

// draftDeleteTree: removes every owner's draft of the tree in the caller's
// Tx, keeps other trees, and is idempotent.
func draftDeleteTree(t *testing.T, p Ports) {
	a, b := ownerOf(t, "a"), ownerOf(t, "b")
	tree, keep := treeOf(t, "gone"), treeOf(t, "keep")
	for _, d := range []domain.Draft{
		startDraft(t, a, tree, agentSpec("A")), startDraft(t, b, tree, agentSpec("B")), startDraft(t, a, keep, agentSpec("K")),
	} {
		must(t, "create", saveDraft(p, d, 0))
	}
	for range 2 {
		must(t, "PurgeTreeDrafts", p.Tx.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			return app.PurgeTreeDrafts(p.Bind(tx), tree)
		}))
	}
	if getDraft(t, p, a, tree) != nil || getDraft(t, p, b, tree) != nil {
		t.Fatal("drafts of the deleted tree remain")
	}
	if getDraft(t, p, a, keep) == nil {
		t.Fatal("draft of another tree was deleted")
	}
}

// draftHint: create, edit and delete each publish a Hint after commit.
func draftHint(t *testing.T, p Ports) {
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	ch := subscribe(t, p)
	v1 := startDraft(t, owner, tree, agentSpec("D"))
	must(t, "create", saveDraft(p, v1, 0))
	expectHint(t, p, ch, string(tree))
	v2, _, err := v1.Edit(agentSpec("E"))
	must(t, "Edit", err)
	must(t, "edit", saveDraft(p, v2, 1))
	expectHint(t, p, ch, string(tree))
	must(t, "Delete", do(p, func(r app.Repos) error { return r.Drafts.Delete(owner, tree, 2) }))
	expectHint(t, p, ch, string(tree))
}
