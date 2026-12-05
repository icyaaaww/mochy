package app

import (
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
)

func withSections(s domain.Spec, sections ...string) domain.Spec {
	s.MemorySections = sections
	if sections == nil {
		s.MemorySections = []string{}
	}
	return s
}

func chatSpec(name string) domain.Spec {
	return domain.Spec{Name: name, Mode: domain.ModeChat, Model: "m1"}
}

// A save that leaves the sections unset (a client that predates them) keeps
// the preset's; [] clears them; a chat result holds none.
func TestUpdatePresetKeepsUnsetMemorySections(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", withSections(spec("A"), "work"))
	up := NewUpdatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user)
	steps := []struct {
		name string
		in   domain.Spec
		want []string
		err  error
	}{
		{"unset keeps", spec("A"), []string{"work"}, nil},
		{"list replaces", withSections(spec("A"), "home", "work"), []string{"home", "work"}, nil},
		{"empty clears", withSections(spec("A")), nil, nil},
		{"list again", withSections(spec("A"), "work"), []string{"work"}, nil},
		{"chat with sections refused", withSections(chatSpec("A"), "work"), nil, domain.ErrModeConflict},
		{"unset chat holds none", chatSpec("A"), nil, nil},
	}
	version := int64(1)
	for _, s := range steps {
		v, err := up.Do(ctx, alice, "p1", s.in, version)
		if !errors.Is(err, s.err) || (s.err == nil) != (err == nil) {
			t.Fatalf("%s: UpdatePreset = %v, want %v", s.name, err, s.err)
		}
		if err != nil {
			continue
		}
		version = v.Ref.Version
		if !slices.Equal(v.Spec.MemorySections, s.want) {
			t.Fatalf("%s: sections = %v, want %v", s.name, v.Spec.MemorySections, s.want)
		}
		stored, err := fakePresets{e.w}.Get(ctx, "alice", "p1")
		if err != nil || !slices.Equal(stored.Spec().MemorySections, s.want) {
			t.Fatalf("%s: stored sections = %v, %v", s.name, stored.Spec().MemorySections, err)
		}
	}
}

// A draft starts from its base's sections when the editor leaves them
// unset, keeps its own on later unset edits, and hands them on when it is
// promoted or saved as a new preset.
func TestDraftKeepsUnsetMemorySections(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", withSections(spec("A"), "work"))
	d, err := e.edit("p1", spec("Edited"), 0)
	if err != nil || !slices.Equal(d.Spec().MemorySections, []string{"work"}) {
		t.Fatalf("first draft sections = %v, %v", d.Spec().MemorySections, err)
	}
	if d, err = e.edit("", spec("Edited"), 1); err != nil || !slices.Equal(d.Spec().MemorySections, []string{"work"}) {
		t.Fatalf("unset edit sections = %v, %v", d.Spec().MemorySections, err)
	}
	if d, err = e.edit("", withSections(spec("Edited"), "home"), 2); err != nil || !slices.Equal(d.Spec().MemorySections, []string{"home"}) {
		t.Fatalf("edit sections = %v, %v", d.Spec().MemorySections, err)
	}
	if d, err = e.edit("", chatSpec("Edited"), 3); err != nil || len(d.Spec().MemorySections) != 0 {
		t.Fatalf("unset chat edit sections = %v, %v", d.Spec().MemorySections, err)
	}
	if _, err = e.edit("", withSections(spec("Edited"), "home"), 4); err != nil {
		t.Fatal(err)
	}
	if _, err = e.edit("", withSections(spec("Edited")), 5); err != nil {
		t.Fatal(err)
	}
	got, err := NewGetDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind).Do(ctx, alice, "t1")
	if err != nil || got == nil || len(got.Spec().MemorySections) != 0 {
		t.Fatalf("[] edit left sections %v, %v", got, err)
	}

	e = newEnv()
	e.create(t, "p1", withSections(spec("A"), "work"))
	if _, err := e.edit("p1", spec("Promoted"), 0); err != nil {
		t.Fatal(err)
	}
	v, err := NewPromoteDraft(fakeAtomic{e.w}, fakeAtomic{e.w}.bind, fakePresets{e.w}, fakePromotions{e.w}).Do(ctx, alice, "t1", 1)
	if err != nil || !slices.Equal(v.Spec.MemorySections, []string{"work"}) {
		t.Fatalf("promoted sections = %v, %v", v.Spec.MemorySections, err)
	}

	e = newEnv()
	e.create(t, "p1", withSections(spec("A"), "work"))
	if _, err := e.edit("p1", spec("Copy"), 0); err != nil {
		t.Fatal(err)
	}
	saveAs := NewSaveDraftAs(fakeAtomic{e.w}, fakeAtomic{e.w}.bind, fakeSaveAs{fakePresets{e.w}, fakePromotions{e.w}})
	v, err = saveAs.Do(ctx, alice, SaveDraftAsInput{Tree: "t1", DraftVersion: 1, ID: "p2", Name: "Copy"})
	if err != nil || !slices.Equal(v.Spec.MemorySections, []string{"work"}) {
		t.Fatalf("saved-as sections = %v, %v", v.Spec.MemorySections, err)
	}
}

// A run's snapshot carries its sections; one written before them decodes
// to none.
func TestRunConfigSnapshotMemorySections(t *testing.T) {
	in := domain.RunConfig{Source: domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 2}, Model: "m1",
		Mode: domain.ModeAgent, MemorySections: []string{"home", "work"}}
	b, err := EncodeRunConfig(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := DecodeRunConfig(b)
	if err != nil || !slices.Equal(out.MemorySections, in.MemorySections) {
		t.Fatalf("round trip sections = %v, %v", out.MemorySections, err)
	}
	old, err := DecodeRunConfig([]byte(`{"v":1,"source":{"kind":"user","id":"p1","version":2},"model":"m1","thinking":"","mode":"agent"}`))
	if err != nil || old.MemorySections != nil {
		t.Fatalf("older snapshot sections = %v, %v", old.MemorySections, err)
	}
}

// A run of an agent preset carries its sections; every way into a chat run
// (the preset as a chat, the built-in chat, a system prompt alone) carries
// none.
func TestRunConfigMemorySectionsByEntry(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", withSections(spec("A"), "work", "home"))
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)
	for _, c := range []struct {
		name string
		sel  RunSelection
		mode domain.Mode
		want []string
	}{
		{"agent preset", RunSelection{PresetID: "p1"}, domain.ModeAgent, []string{"work", "home"}},
		{"preset as a chat", RunSelection{PresetID: "p1", Chat: true}, domain.ModeChat, nil},
		{"built-in chat", RunSelection{PresetID: "builtin:chat", Model: "m1"}, domain.ModeChat, nil},
		{"system prompt alone", RunSelection{SystemPrompt: "P", Model: "m1"}, domain.ModeChat, nil},
	} {
		rc, err := r.ForRun(ctx, "alice", c.sel)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		cfg, err := DecodeRunConfig(rc.Body)
		if err != nil {
			t.Fatal(err)
		}
		if rc.Mode != c.mode || !slices.Equal(cfg.MemorySections, c.want) {
			t.Fatalf("%s: mode %q sections %v, want %q %v", c.name, rc.Mode, cfg.MemorySections, c.mode, c.want)
		}
	}
}
