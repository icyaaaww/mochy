package contracttest

import (
	"context"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// draftOn stores a draft based on base at its current version.
func draftOn(t *testing.T, p Ports, base domain.Preset, tree kernel.TreeID, s domain.Spec) domain.Draft {
	t.Helper()
	ref := base.View().Ref
	d, _, err := domain.StartDraft(base.Owner(), tree, ref, s)
	must(t, "StartDraft", err)
	must(t, "save draft", saveDraft(p, d, 0))
	return d
}

func promoted(t *testing.T, d domain.Draft, base domain.Preset) domain.Preset {
	t.Helper()
	up, err := domain.PromoteDraft(d, &base)
	must(t, "PromoteDraft", err)
	return up
}

func wantPreset(t *testing.T, p Ports, want domain.Preset) {
	t.Helper()
	got, err := p.Presets.Get(context.Background(), want.Owner(), want.ID())
	must(t, "Get", err)
	if !reflect.DeepEqual(got.Snapshot(), want.Snapshot()) {
		t.Fatalf("preset = %+v, want %+v", got.Snapshot(), want.Snapshot())
	}
}

// promote writes the draft into its base and deletes the draft; a retry
// finds no draft.
func promote(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	base := create(t, p, newPreset(t, owner, "base", agentSpec("Base")))
	d := draftOn(t, p, base, tree, agentSpec("Promoted"))
	up := promoted(t, d, base)
	stored, err := p.Promotions.Promote(ctx, up, base.Version(), owner, tree, d.Version())
	must(t, "Promote", err)
	if !reflect.DeepEqual(stored.Snapshot(), up.Snapshot()) {
		t.Fatalf("Promote returned %+v, want %+v", stored.Snapshot(), up.Snapshot())
	}
	wantPreset(t, p, up)
	if getDraft(t, p, owner, tree) != nil {
		t.Fatal("draft remains after Promote")
	}
	_, err = p.Promotions.Promote(ctx, up, base.Version(), owner, tree, d.Version())
	wantErr(t, "retry", err, domain.ErrDraftNotFound)
}

// promoteConflict: a stale base or draft version rolls both writes back.
func promoteConflict(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	base := create(t, p, newPreset(t, owner, "base", agentSpec("Base")))
	d := draftOn(t, p, base, tree, agentSpec("Promoted"))
	up := promoted(t, d, base)
	_, err := p.Promotions.Promote(ctx, up, base.Version(), owner, tree, d.Version()+1)
	wantErr(t, "stale draft", err, domain.ErrConflict)
	_, err = p.Promotions.Promote(ctx, up, base.Version()+1, owner, tree, d.Version())
	wantErr(t, "stale base", err, domain.ErrConflict)
	wantPreset(t, p, base)
	if getDraft(t, p, owner, tree) == nil {
		t.Fatal("draft deleted by a failed Promote")
	}
}

// promoteNameTaken: a draft renamed onto another preset's name is refused
// and nothing changes.
func promoteNameTaken(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	base := create(t, p, newPreset(t, owner, "base", agentSpec("Base")))
	create(t, p, newPreset(t, owner, "taken", chatSpec("Taken")))
	d := draftOn(t, p, base, tree, agentSpec("Taken"))
	up := promoted(t, d, base)
	_, err := p.Promotions.Promote(ctx, up, base.Version(), owner, tree, d.Version())
	wantErr(t, "Promote", err, domain.ErrNameTaken)
	wantPreset(t, p, base)
	if getDraft(t, p, owner, tree) == nil {
		t.Fatal("draft deleted by a failed Promote")
	}
}

// saveAs creates a new preset from the draft and deletes the draft; the
// base is untouched.
func saveAs(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	base := create(t, p, newPreset(t, owner, "base", agentSpec("Base")))
	d := draftOn(t, p, base, tree, agentSpec("Copy"))
	created := newPreset(t, owner, "copy", d.Spec())
	stored, err := p.Promotions.SaveAs(ctx, created, owner, tree, d.Version())
	must(t, "SaveAs", err)
	if !reflect.DeepEqual(stored.Snapshot(), created.Snapshot()) {
		t.Fatalf("SaveAs = %+v, want %+v", stored.Snapshot(), created.Snapshot())
	}
	wantPreset(t, p, created)
	wantPreset(t, p, base)
	if getDraft(t, p, owner, tree) != nil {
		t.Fatal("draft remains after SaveAs")
	}
	_, err = p.Promotions.SaveAs(ctx, created, owner, tree, d.Version())
	wantErr(t, "retry", err, domain.ErrDraftNotFound)
}

// saveAsConflict: a stale draft, a taken name or a taken id with another
// Spec roll back; the draft stays.
func saveAsConflict(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, tree := ownerOf(t, "o"), treeOf(t, "t")
	base := create(t, p, newPreset(t, owner, "base", agentSpec("Base")))
	d := draftOn(t, p, base, tree, agentSpec("Copy"))
	_, err := p.Promotions.SaveAs(ctx, newPreset(t, owner, "copy", d.Spec()), owner, tree, d.Version()+1)
	wantErr(t, "stale draft", err, domain.ErrConflict)
	_, err = p.Promotions.SaveAs(ctx, newPreset(t, owner, "copy", agentSpec("Base")), owner, tree, d.Version())
	wantErr(t, "taken name", err, domain.ErrNameTaken)
	_, err = p.Promotions.SaveAs(ctx, newPreset(t, owner, "base", agentSpec("Other")), owner, tree, d.Version())
	wantErr(t, "taken id", err, domain.ErrConflict)
	if getDraft(t, p, owner, tree) == nil {
		t.Fatal("draft deleted by a failed SaveAs")
	}
	if _, err := p.Presets.Get(ctx, owner, "copy"); err == nil {
		t.Fatal("refused SaveAs stored a preset")
	}
}
