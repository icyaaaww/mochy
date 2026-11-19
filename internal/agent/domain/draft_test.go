package domain

import (
	"errors"
	"slices"
	"testing"
)

func TestDraftLifecycle(t *testing.T) {
	base := PresetRef{Kind: RefUser, ID: "p1", Version: 3}
	d, ev, err := StartDraft("o1", "t1", base, agentSpec())
	if err != nil || d.Version() != 1 || d.Base() != base || ev != (DraftChanged{"o1", "t1"}) {
		t.Fatalf("StartDraft = %+v %+v %v", d.Snapshot(), ev, err)
	}
	next := agentSpec()
	next.Instructions = "be brief"
	e, _, err := d.Edit(next)
	if err != nil || e.Version() != 2 || e.Spec().Instructions != "be brief" || e.Base() != base {
		t.Fatalf("Edit = %+v %v", e.Snapshot(), err)
	}
	if _, _, err := d.Edit(Spec{Name: "x", Mode: ModeChat, ToolGroups: []string{"fs"}}); !errors.Is(err, ErrModeConflict) {
		t.Fatalf("invalid Edit = %v", err)
	}
	if got := e.Discard(); got != (DraftChanged{"o1", "t1"}) {
		t.Fatalf("Discard = %+v", got)
	}
	r, err := RestoreDraft(e.Snapshot())
	if err != nil || r.Version() != 2 {
		t.Fatalf("RestoreDraft = %v", err)
	}
	for _, bad := range []PresetRef{{Kind: RefDraft, ID: "p1"}, {Kind: "", ID: "p1"}} {
		if _, _, err := StartDraft("o1", "t1", bad, agentSpec()); !errors.Is(err, ErrInvalidSpec) {
			t.Fatalf("StartDraft base %+v = %v", bad, err)
		}
	}
}

func TestPromoteDraft(t *testing.T) {
	userBase, _, _ := NewPreset("o1", "p1", agentSpec())
	moved, _, _ := userBase.Update(agentSpec())
	other, _, _ := NewPreset("o1", "p2", agentSpec())
	edited := agentSpec()
	edited.Description = "edited"
	draftOn := func(ref PresetRef) Draft {
		d, _, err := StartDraft("o1", "t1", ref, edited)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	userDraft := draftOn(PresetRef{RefUser, "p1", 1})
	cases := []struct {
		name string
		d    Draft
		base *Preset
		want error
	}{
		{"in place", userDraft, &userBase, nil},
		{"base changed", userDraft, &moved, ErrBaseChanged},
		{"base deleted", userDraft, nil, ErrSaveAsRequired},
		{"builtin base", draftOn(PresetRef{RefBuiltin, "builtin:agent", 1}), nil, ErrSaveAsRequired},
		{"wrong base", userDraft, &other, ErrConflict},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p, err := PromoteDraft(c.d, c.base)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("PromoteDraft = %v, want %v", err, c.want)
			}
			if err == nil && (p.Version() != 2 || p.Spec().Description != "edited" || p.ID() != "p1") {
				t.Fatalf("promoted = %+v", p.Snapshot())
			}
		})
	}
}

func TestBuiltinsAndListAgents(t *testing.T) {
	bs := Builtins()
	for _, b := range bs {
		if !IsBuiltinID(b.Ref.ID) || !b.ReadOnly || b.Spec.Model != "" || b.Ref.Kind != RefBuiltin {
			t.Fatalf("builtin %+v", b)
		}
		if err := ValidateSpec(b.Spec); err != nil {
			t.Fatalf("builtin %q spec: %v", b.Ref.ID, err)
		}
		if got, ok := FindBuiltin(b.Ref.ID); !ok || got.Ref != b.Ref {
			t.Fatalf("FindBuiltin(%q) = %+v %v", b.Ref.ID, got, ok)
		}
	}
	if _, ok := FindBuiltin("builtin:none"); ok {
		t.Fatal("FindBuiltin found an unknown id")
	}
	mk := func(id PresetID, name string) Preset {
		s := agentSpec()
		s.Name = name
		p, _, err := NewPreset("o1", id, s)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	got := ListAgents(bs, []Preset{mk("z", "Beta"), mk("y", "Alpha"), mk("x", "Beta")})
	var ids []PresetID
	for _, v := range got {
		ids = append(ids, v.Ref.ID)
	}
	want := append([]PresetID{bs[0].Ref.ID, bs[1].Ref.ID}, "y", "x", "z")
	if !slices.Equal(ids, want) {
		t.Fatalf("ListAgents ids = %v, want %v", ids, want)
	}
	if len(ListAgents(bs, nil)) != len(bs) {
		t.Fatal("ListAgents with no user presets")
	}
}

func TestBuiltinToolGroups(t *testing.T) {
	tests := []struct {
		id   PresetID
		want []string
	}{
		{"builtin:chat", nil},
		{"builtin:agent", []string{"fs", "shell", "todo", "web", "interaction"}},
	}
	for _, tt := range tests {
		b, ok := FindBuiltin(tt.id)
		if !ok {
			t.Fatalf("FindBuiltin(%q) not found", tt.id)
		}
		if !slices.Equal(b.Spec.ToolGroups, tt.want) {
			t.Errorf("%s ToolGroups = %v, want %v", tt.id, b.Spec.ToolGroups, tt.want)
		}
	}
}
