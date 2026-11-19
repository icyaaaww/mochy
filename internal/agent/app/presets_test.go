package app

import (
	"context"
	"errors"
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
