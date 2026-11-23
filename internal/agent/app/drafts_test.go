package app

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

func (e *env) edit(base domain.PresetID, s domain.Spec, expected int64) (domain.Draft, error) {
	uc := NewEditDraft(fakePresets{e.w}, e.trees, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.groups, e.global, e.user)
	return uc.Do(ctx, alice, EditDraftInput{Tree: "t1", Base: base, Spec: s, ExpectedVersion: expected})
}

func TestEditDraft(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	d, err := e.edit("p1", spec("Edited"), 0)
	if err != nil || d.Version() != 1 || d.Base() != (domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1}) {
		t.Fatalf("first edit = %+v %v", d.Snapshot(), err)
	}
	cases := []struct {
		name     string
		base     domain.PresetID
		expected int64
		edit     func(*domain.Spec)
		want     error
	}{
		{"concurrent first edit", "p1", 0, func(*domain.Spec) {}, domain.ErrConflict},
		{"stale version", "", 5, func(*domain.Spec) {}, domain.ErrConflict},
		{"invalid spec", "", 1, func(s *domain.Spec) { s.Mode = domain.ModeChat }, domain.ErrModeConflict},
		{"edit", "", 1, func(s *domain.Spec) { s.Instructions = "v2" }, nil},
		{"level the model lacks", "", 2, func(s *domain.Spec) { s.Instructions, s.Thinking = "v2", "low" }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := spec("Edited")
			c.edit(&s)
			_, err := e.edit(c.base, s, c.expected)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("EditDraft = %v, want %v", err, c.want)
			}
		})
	}
	got, err := NewGetDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind).Do(ctx, alice, "t1")
	if err != nil || got == nil || got.Version() != 3 || got.Spec().Instructions != "v2" || got.Spec().Thinking != "low" {
		t.Fatalf("GetDraft = %+v %v", got, err)
	}
	e2 := newEnv()
	if _, err := e2.edit("missing", spec("X"), 0); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("draft on missing base = %v", err)
	}
	if _, err := e2.edit("", spec("X"), 3); !errors.Is(err, domain.ErrDraftNotFound) {
		t.Fatalf("edit missing draft = %v", err)
	}
	if d, err := e2.edit("builtin:agent", spec("X"), 0); err != nil || d.Base().Kind != domain.RefBuiltin {
		t.Fatalf("draft on builtin = %+v %v", d.Snapshot(), err)
	}
}

// A draft is only for a tree of the caller's: another owner's tree and a
// missing one are refused alike, before the base or the spec is looked at,
// and no draft is written.
func TestEditDraftRefusesATreeNotTheCallers(t *testing.T) {
	for _, c := range []struct {
		name     string
		tree     string
		base     domain.PresetID
		expected int64
	}{
		{"another owner's tree", "t2", "builtin:agent", 0},
		{"another owner's tree, editing", "t2", "", 1},
		{"another owner's tree, missing base", "t2", "missing", 0},
		{"missing tree", "t9", "builtin:agent", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			uc := NewEditDraft(fakePresets{e.w}, e.trees, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.groups, e.global, e.user)
			_, err := uc.Do(ctx, alice, EditDraftInput{Tree: kernel.TreeID(c.tree), Base: c.base, Spec: spec("X"),
				ExpectedVersion: c.expected})
			if !errors.Is(err, convdomain.ErrTreeNotFound) {
				t.Fatalf("EditDraft = %v, want ErrTreeNotFound", err)
			}
			if len(e.w.drafts) != 0 {
				t.Fatalf("refused edit wrote drafts %v", e.w.drafts)
			}
		})
	}
}

func TestDiscardAndPurgeDrafts(t *testing.T) {
	e := newEnv()
	if _, err := e.edit("builtin:agent", spec("X"), 0); err != nil {
		t.Fatal(err)
	}
	discard := NewDiscardDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind)
	if err := discard.Do(ctx, alice, "t1", 9); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale discard = %v", err)
	}
	if err := discard.Do(ctx, alice, "t1", 1); err != nil {
		t.Fatalf("discard = %v", err)
	}
	if d, _ := NewGetDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind).Do(ctx, alice, "t1"); d != nil {
		t.Fatal("draft survived discard")
	}
	if _, err := e.edit("builtin:agent", spec("X"), 0); err != nil {
		t.Fatal(err)
	}
	r := Repos{Drafts: fakeDrafts{e.w}}
	for i := 0; i < 2; i++ {
		if err := PurgeTreeDrafts(r, "t1"); err != nil {
			t.Fatalf("purge %d = %v", i, err)
		}
	}
	if len(e.w.drafts) != 0 {
		t.Fatal("purge left drafts")
	}
}

func TestPromoteDraft(t *testing.T) {
	cases := []struct {
		name  string
		base  domain.PresetID
		after func(e *env)
		want  error
	}{
		{"in place", "p1", func(*env) {}, nil},
		{"base changed", "p1", func(e *env) {
			p, _ := fakePresets{e.w}.Get(ctx, "alice", "p1")
			next, _, _ := p.Update(spec("Moved"))
			if _, err := e.w.save(next, 1); err != nil {
				panic(err)
			}
		}, domain.ErrBaseChanged},
		{"base deleted", "p1", func(e *env) { delete(e.w.presets, presetKey{"alice", "p1"}) }, domain.ErrSaveAsRequired},
		{"builtin base", "builtin:agent", func(*env) {}, domain.ErrSaveAsRequired},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			e.create(t, "p1", spec("A"))
			if _, err := e.edit(c.base, spec("Promoted"), 0); err != nil {
				t.Fatal(err)
			}
			c.after(e)
			uc := NewPromoteDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind, fakePresets{e.w}, fakePromotions{e.w})
			v, err := uc.Do(ctx, alice, "t1", 1)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("PromoteDraft = %v, want %v", err, c.want)
			}
			if err != nil {
				return
			}
			if v.Ref.Version != 2 || v.Spec.Name != "Promoted" || len(e.w.drafts) != 0 {
				t.Fatalf("promoted = %+v, drafts %d", v, len(e.w.drafts))
			}
			if _, err := uc.Do(ctx, alice, "t1", 1); !errors.Is(err, domain.ErrDraftNotFound) {
				t.Fatalf("retry = %v", err)
			}
		})
	}
}

func TestSaveDraftAs(t *testing.T) {
	e := newEnv()
	if _, err := e.edit("builtin:agent", spec("X"), 0); err != nil {
		t.Fatal(err)
	}
	uc := NewSaveDraftAs(fakeAtomic{e.w}, fakeAtomic{e.w}.bind, fakeSaveAs{fakePresets{e.w}, fakePromotions{e.w}})
	if _, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "builtin:x", Name: "Mine"}); !errors.Is(err, domain.ErrReservedID) {
		t.Fatalf("reserved id = %v", err)
	}
	if _, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 2, ID: "p9", Name: "Mine"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale draft = %v", err)
	}
	v, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p9", Name: "Mine"})
	if err != nil || v.Ref != (domain.PresetRef{Kind: domain.RefUser, ID: "p9", Version: 1}) || v.Spec.Name != "Mine" || len(e.w.drafts) != 0 {
		t.Fatalf("SaveDraftAs = %+v %v", v, err)
	}
	retry, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p9", Name: "Mine"})
	if err != nil || retry.Ref != v.Ref || retry.Spec.Name != "Mine" {
		t.Fatalf("retry = %+v %v, want %+v", retry, err, v)
	}
	if _, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p9", Name: "Other"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("retry with another name = %v", err)
	}
	if _, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p10", Name: "Mine"}); !errors.Is(err, domain.ErrDraftNotFound) {
		t.Fatalf("new id without draft = %v", err)
	}
}

func TestSaveDraftAsConflictWithDraft(t *testing.T) {
	e := newEnv()
	e.create(t, "p9", spec("Mine"))
	if _, err := e.edit("builtin:agent", spec("X"), 0); err != nil {
		t.Fatal(err)
	}
	uc := NewSaveDraftAs(fakeAtomic{e.w}, fakeAtomic{e.w}.bind, fakeSaveAs{fakePresets{e.w}, fakePromotions{e.w}})
	if _, err := uc.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p9", Name: "Mine2"}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same id, other spec = %v", err)
	}
}
