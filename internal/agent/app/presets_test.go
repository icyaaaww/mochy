package app

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

var (
	alice = kernel.Principal{Owner: "alice"}
	ctx   = context.Background()
	m1    = domain.ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh}}
)

type env struct {
	w      *world
	models fakeModels
	groups fakeGroups
	global fakeGlobal
	user   fakeUser
	trees  fakeTrees
}

func newEnv() *env {
	return &env{
		w:      newWorld(),
		models: fakeModels{"m1": m1, "nowindow": {ThinkingLevels: []kernel.ThinkingLevel{kernel.ThinkingOff}}},
		groups: fakeGroups{"fs", "web"},
		global: fakeGlobal{"pdf": skillMD("pdf", "global pdf"), "sql": skillMD("sql", "global sql")},
		user:   fakeUser{"alice": {"pdf": skillMD("pdf", "my pdf"), "broken": "no manifest"}},
		trees:  fakeTrees{"t1": "alice", "t2": "bob"},
	}
}

func skillMD(name, desc string) string {
	return "---\nname: " + name + "\ndescription: " + desc + "\n---\nbody of " + desc
}

func spec(name string) domain.Spec {
	return domain.Spec{Name: name, Mode: domain.ModeAgent, Model: "m1", Thinking: "high", ToolGroups: []string{"fs"}, Skills: []domain.SkillName{"pdf"}}
}

func (e *env) create(t *testing.T, id domain.PresetID, s domain.Spec) domain.PresetView {
	t.Helper()
	v, err := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user).Do(ctx, alice, id, s)
	if err != nil {
		t.Fatalf("CreatePreset(%q) = %v", id, err)
	}
	return v
}

func TestCreatePreset(t *testing.T) {
	cases := []struct {
		name string
		id   domain.PresetID
		edit func(*domain.Spec)
		want error
	}{
		{"idempotent retry", "p1", func(*domain.Spec) {}, nil},
		{"same id other spec", "p1", func(s *domain.Spec) { s.Description = "x" }, domain.ErrConflict},
		{"name taken", "p2", func(*domain.Spec) {}, domain.ErrNameTaken},
		{"reserved id", "builtin:p", func(*domain.Spec) {}, domain.ErrReservedID},
		// Old agent_usecase.validateToolsAndSkills: the model and its
		// thinking are judged when a run starts, not on save.
		{"unknown model saved", "p4", func(s *domain.Spec) { s.Name, s.Model = "D", "nope" }, nil},
		{"level the model lacks saved", "p5", func(s *domain.Spec) { s.Name, s.Thinking = "C", "max" }, nil},
		{"unknown group", "p3", func(s *domain.Spec) { s.Name, s.ToolGroups = "B", []string{"x"} }, errUnknownGroup},
		{"empty model ok", "p3", func(s *domain.Spec) { s.Name, s.Model = "B", "" }, nil},
	}
	e := newEnv()
	first := e.create(t, "p1", spec("A"))
	if first.Ref != (domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1}) {
		t.Fatalf("created ref = %+v", first.Ref)
	}
	uc := NewCreatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := spec("A")
			c.edit(&s)
			_, err := uc.Do(ctx, alice, c.id, s)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("CreatePreset = %v, want %v", err, c.want)
			}
		})
	}
}

func TestUpdateAndDeletePreset(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	up := NewUpdatePreset(fakePresets{e.w}, e.models, e.groups, e.global, e.user)
	del := NewDeletePreset(fakePresets{e.w})
	if _, err := up.Do(ctx, alice, "builtin:agent", spec("A"), 1); !errors.Is(err, domain.ErrBuiltinReadOnly) {
		t.Fatalf("update builtin = %v", err)
	}
	if err := del.Do(ctx, alice, "builtin:chat", 1); !errors.Is(err, domain.ErrBuiltinReadOnly) {
		t.Fatalf("delete builtin = %v", err)
	}
	if _, err := up.Do(ctx, alice, "p1", spec("A2"), 7); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale update = %v", err)
	}
	v, err := up.Do(ctx, alice, "p1", spec("A2"), 1)
	if err != nil || v.Ref.Version != 2 || v.Spec.Name != "A2" {
		t.Fatalf("update = %+v %v", v, err)
	}
	if _, err := up.Do(ctx, alice, "missing", spec("A"), 1); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("update missing = %v", err)
	}
	if err := del.Do(ctx, alice, "p1", 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := del.Do(ctx, alice, "p1", 2); err != nil {
		t.Fatalf("delete = %v", err)
	}
	if _, err := NewGetAgent(fakePresets{e.w}).Do(ctx, alice, "p1"); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("get deleted = %v", err)
	}
}

func TestListAndGetAgents(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	list, err := NewListAgents(fakePresets{e.w}).Do(ctx, alice)
	n := len(domain.Builtins())
	if err != nil || len(list) != n+1 || !list[0].ReadOnly || list[n].Ref.ID != "p1" {
		t.Fatalf("ListAgents = %+v %v", list, err)
	}
	other, _ := NewListAgents(fakePresets{e.w}).Do(ctx, kernel.Principal{Owner: "bob"})
	if len(other) != n {
		t.Fatalf("bob sees %d agents", len(other))
	}
	get := NewGetAgent(fakePresets{e.w})
	if v, err := get.Do(ctx, alice, "builtin:agent"); err != nil || !v.ReadOnly {
		t.Fatalf("get builtin = %+v %v", v, err)
	}
	if _, err := get.Do(ctx, alice, "builtin:nope"); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("get unknown builtin = %v", err)
	}
}

func TestPatchPresetOverrides(t *testing.T) {
	e := newEnv()
	base := spec("Coder")
	base.Description = "Writes clean Go"
	base.Instructions = "Follow AGENTS.md strictly."
	base.ImageModel = "img-1"
	e.create(t, "p1", base)
	e.create(t, "p2", spec("Reviewer"))
	e.create(t, "p-chat", domain.Spec{Name: "Chatty", Mode: domain.ModeChat, Instructions: "Be concise."})

	patch := NewPatchPresetOverrides(fakePresets{e.w}, e.groups, e.global, e.user)

	// Sparse patch updates only whitelist fields and preserves Instructions, Description, Mode.
	newModel := domain.CatalogModelID("m2")
	newThinking := kernel.ThinkingOff
	newTools := []string{"web"}
	newSkills := []domain.SkillName{"sql"}
	clearImg := domain.CatalogModelID("")
	v, err := patch.Do(ctx, alice, "p1", 1, nil, domain.PresetOverrides{
		Model:      &newModel,
		ImageModel: &clearImg,
		Thinking:   &newThinking,
		ToolGroups: &newTools,
		Skills:     &newSkills,
	})
	if err != nil {
		t.Fatalf("PatchPresetOverrides = %v", err)
	}
	if v.Ref.Version != 2 || v.Spec.Name != "Coder" || v.Spec.Description != "Writes clean Go" ||
		v.Spec.Instructions != "Follow AGENTS.md strictly." || v.Spec.Mode != domain.ModeAgent ||
		v.Spec.Model != "m2" || v.Spec.ImageModel != "" || v.Spec.Thinking != kernel.ThinkingOff ||
		!slices.Equal(v.Spec.ToolGroups, []string{"web"}) || !slices.Equal(v.Spec.Skills, []domain.SkillName{"sql"}) {
		t.Fatalf("patched view = %+v", v)
	}

	// Optional rename + explicit empty slices clear tools/skills while keeping instructions.
	renamed := "Coder Pro"
	emptyTools := []string{}
	emptySkills := []domain.SkillName{}
	v2, err := patch.Do(ctx, alice, "p1", 2, &renamed, domain.PresetOverrides{
		ToolGroups: &emptyTools,
		Skills:     &emptySkills,
	})
	if err != nil {
		t.Fatalf("second patch = %v", err)
	}
	if v2.Ref.Version != 3 || v2.Spec.Name != "Coder Pro" || v2.Spec.Instructions != "Follow AGENTS.md strictly." ||
		len(v2.Spec.ToolGroups) != 0 || len(v2.Spec.Skills) != 0 {
		t.Fatalf("second patched view = %+v", v2)
	}

	// Error cases.
	taken := "Reviewer"
	badTools := []string{"unknown-group"}
	badSkills := []domain.SkillName{"missing-skill"}
	chatTools := []string{"fs"}
	for _, tc := range []struct {
		name    string
		id      domain.PresetID
		version int64
		rename  *string
		ov      domain.PresetOverrides
		want    error
	}{
		{"empty patch", "p1", 3, nil, domain.PresetOverrides{}, domain.ErrInvalidSpec},
		{"stale version", "p1", 2, nil, domain.PresetOverrides{Model: &newModel}, domain.ErrConflict},
		{"missing preset", "nope", 1, nil, domain.PresetOverrides{Model: &newModel}, domain.ErrPresetNotFound},
		{"builtin read-only", "builtin:agent", 1, nil, domain.PresetOverrides{Model: &newModel}, domain.ErrBuiltinReadOnly},
		{"duplicate name", "p1", 3, &taken, domain.PresetOverrides{}, domain.ErrNameTaken},
		{"unknown tool group", "p1", 3, nil, domain.PresetOverrides{ToolGroups: &badTools}, domain.ErrInvalidSpec},
		{"unknown skill", "p1", 3, nil, domain.PresetOverrides{Skills: &badSkills}, domain.ErrUnknownSkill},
		{"chat mode conflict", "p-chat", 1, nil, domain.PresetOverrides{ToolGroups: &chatTools}, domain.ErrModeConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := patch.Do(ctx, alice, tc.id, tc.version, tc.rename, tc.ov); !errors.Is(err, tc.want) {
				t.Fatalf("PatchPresetOverrides = %v, want %v", err, tc.want)
			}
		})
	}
}
