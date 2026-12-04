package app

import (
	"context"
	"errors"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

type fixedModel modeldomain.ModelID

func (m fixedModel) DefaultModel(context.Context, kernel.OwnerID) (modeldomain.ModelID, error) {
	return modeldomain.ModelID(m), nil
}

// deletedModel is a deployment default the owner deleted.
type deletedModel struct{}

func (deletedModel) DefaultModel(context.Context, kernel.OwnerID) (modeldomain.ModelID, error) {
	return "", modelapp.ErrNotFound
}

func tools(gs ...string) *[]string { return &gs }

// deployment is a process that registered fs and web.
func (e *env) deployment(d domain.AgentDefaults) Option {
	return WithAgentDefaults(d, []string{"fs", "web"}, e.groups)
}

func (e *env) resolveWith(t *testing.T, c domain.AgentChoice, ov domain.RunOverrides, opts ...Option) (domain.RunConfig, Resolved) {
	t.Helper()
	r, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user, opts...).Do(ctx, "alice", c, ov)
	if err != nil {
		t.Fatalf("Resolve = %v", err)
	}
	cfg, err := DecodeRunConfig(r.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, r
}

// Agent rows 15 and 17: tools unset gives every registered group, [] none,
// and default_config is independent per call. The agent built-in carries
// every registered group whatever the defaults say.
func TestDefaultConfigTools(t *testing.T) {
	e := newEnv()
	cases := []struct {
		name string
		in   *[]string
		want []string
	}{
		{"unset gives all", nil, []string{"fs", "web"}},
		{"empty gives none", tools(), []string{}},
		{"unavailable dropped", tools("web", "s3"), []string{"web"}},
	}
	for _, c := range cases {
		u := NewDefaultConfig(e.deployment(domain.AgentDefaults{ToolGroups: c.in}))
		got := u.Do()
		if !reflect.DeepEqual(got.ToolGroups, c.want) {
			t.Fatalf("%s: tool groups = %#v, want %#v", c.name, got.ToolGroups, c.want)
		}
		if len(got.ToolGroups) > 0 {
			got.ToolGroups[0] = "changed"
			if u.Do().ToolGroups[0] == "changed" {
				t.Fatalf("%s: caller modified defaults", c.name)
			}
		}
		agent, err := NewGetAgent(fakePresets{e.w}, e.deployment(domain.AgentDefaults{ToolGroups: c.in})).Do(ctx, alice, "builtin:agent")
		if err != nil || !reflect.DeepEqual(agent.Spec.ToolGroups, []string{"fs", "web"}) {
			t.Fatalf("%s: builtin agent = %+v %v", c.name, agent.Spec, err)
		}
	}
	if got := NewDefaultConfig().Do(); len(got.ToolGroups) != 0 || got.Skills == nil {
		t.Fatalf("no defaults = %+v", got)
	}
}

// Old resolveRunConfig with agent_id beside a runtime agent config: the run
// keeps the saved agent's id and name, so its replies are that agent's,
// while the prompt, tools, skills, model and thinking are the inline
// config's alone, the preset's own never filling a gap.
func TestResolveInlineNamingAPresetRunsAsThatPreset(t *testing.T) {
	e := newEnv()
	p := e.create(t, "p1", spec("Saved"))
	in := domain.Spec{Mode: domain.ModeAgent, Instructions: "edited on screen", ToolGroups: []string{}}
	cfg, r := e.resolveWith(t, domain.AgentChoice{PresetID: "p1", Inline: &in}, domain.RunOverrides{}, WithDefaultModel(fixedModel("nowindow")))
	if cfg.Source != p.Ref || cfg.Name != "Saved" {
		t.Fatalf("source = %+v name %q, want %+v name Saved", cfg.Source, cfg.Name, p.Ref)
	}
	if cfg.Instructions != "edited on screen" || len(cfg.ToolGroups) != 0 || len(cfg.SkillNames) != 0 || len(r.Selection.Skills) != 0 {
		t.Fatalf("preset settings leaked into the inline config: %+v", cfg)
	}
	if cfg.Model != "nowindow" || cfg.Thinking != "" {
		t.Fatalf("model %q thinking %q, want the deployment default and no thinking", cfg.Model, cfg.Thinking)
	}
}

// Agent row 15 and old TestRuntimeAgentAcceptsExplicitEmptyTools: an inline
// config is the whole config, so empty tools, empty instructions and auto
// thinking stay so even with a preset and defaults around.
func TestResolveInlineIsTheWholeConfig(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	dep := e.deployment(domain.AgentDefaults{Instructions: "house rules", Thinking: "high"})
	cfg, r := e.resolveWith(t, domain.AgentChoice{Inline: &domain.Spec{Mode: domain.ModeAgent, Model: "m1", ToolGroups: []string{}}}, domain.RunOverrides{}, dep)
	if len(cfg.ToolGroups) != 0 || len(r.Selection.Groups) != 0 || len(r.Selection.Skills) != 0 {
		t.Fatalf("empty tools fell back: %+v / %+v", cfg, r.Selection)
	}
	if cfg.Instructions != "" || cfg.Thinking != "" || cfg.Source.Kind != domain.RefInline {
		t.Fatalf("inline fell back: %+v", cfg)
	}
	// Old TestAgentOnlySendsConfiguredSystemPrompt: the instructions are the
	// request's system prompt as given; selected skills add nothing to them.
	for _, prompt := range []string{"", "Answer in Chinese."} {
		in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Instructions: prompt, Skills: []domain.SkillName{"sql"}}
		cfg, _ := e.resolveWith(t, domain.AgentChoice{Inline: &in}, domain.RunOverrides{}, dep)
		if cfg.Instructions != prompt || len(cfg.SkillNames) != 1 {
			t.Fatalf("prompt %q: instructions = %q, skills %+v", prompt, cfg.Instructions, cfg.SkillNames)
		}
	}
	bad := domain.Spec{Mode: domain.ModeChat, Model: "m1", ToolGroups: []string{"fs"}}
	_, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user).Do(ctx, "alice", domain.AgentChoice{Inline: &bad}, domain.RunOverrides{})
	if !errors.Is(err, domain.ErrModeConflict) {
		t.Fatalf("bad inline = %v, want ErrModeConflict", err)
	}
}

// Old TestChatWithoutAgent_UsesDefault: no selection is chat mode on the
// default model and mounts no tools. The deployment's agent defaults are
// not applied: they only seed a new configuration (old DefaultConfig, used
// by GET /agents alone).
func TestResolveNoSelectionIsChat(t *testing.T) {
	e := newEnv()
	dep := e.deployment(domain.AgentDefaults{Instructions: "house rules", Thinking: "high", Skills: []domain.SkillName{"sql"}})
	cfg, r := e.resolveWith(t, domain.AgentChoice{}, domain.RunOverrides{}, dep, WithDefaultModel(fixedModel("m1")))
	if cfg.Mode != domain.ModeChat || cfg.Model != "m1" || cfg.Instructions != "" || cfg.Thinking != "" {
		t.Fatalf("cfg = %+v", cfg)
	}
	if len(r.Selection.Groups) != 0 || len(r.Selection.Skills) != 0 || cfg.Source.ID != "builtin:chat" {
		t.Fatalf("chat mounted tools or skills: %+v", r.Selection)
	}
	_, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user, dep).Do(ctx, "alice", domain.AgentChoice{}, domain.RunOverrides{})
	if !errors.Is(err, domain.ErrModelRequired) {
		t.Fatalf("chat without any model = %v, want ErrModelRequired", err)
	}
}

func TestResolveDefaultModel(t *testing.T) {
	e := newEnv()
	inline := &domain.Spec{Mode: domain.ModeAgent}
	cfg, _ := e.resolveWith(t, domain.AgentChoice{Inline: inline}, domain.RunOverrides{}, WithDefaultModel(fixedModel("m1")))
	if cfg.Model != "m1" {
		t.Fatalf("model = %q", cfg.Model)
	}
	m := domain.CatalogModelID("nowindow")
	if cfg, _ := e.resolveWith(t, domain.AgentChoice{Inline: inline}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Model: &m}},
		WithDefaultModel(fixedModel("m1"))); cfg.Model != "nowindow" {
		t.Fatalf("override lost to the default model: %q", cfg.Model)
	}
	for _, opts := range [][]Option{nil, {WithDefaultModel(fixedModel(""))}, {WithDefaultModel(deletedModel{})}} {
		_, err := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user, opts...).Do(ctx, "alice", domain.AgentChoice{Inline: inline}, domain.RunOverrides{})
		if !errors.Is(err, domain.ErrModelRequired) {
			t.Fatalf("no default = %v, want ErrModelRequired", err)
		}
	}
}

// Agent row 39: the common built-in exists once across restarts, an empty
// reorder is refused, and the list follows the reorder.
func TestReorderAndBuiltinOnce(t *testing.T) {
	e := newEnv()
	for _, id := range []domain.PresetID{"p1", "p2", "p3"} {
		e.create(t, id, spec("N"+string(id)))
	}
	reorder := NewReorderPresets(fakePresets{e.w})
	for _, bad := range [][]domain.PresetID{nil, {}, {"p1", "p2"}, {"p1", "p2", "p3", "p4"}, {"p1", "p1", "p2"}} {
		if err := reorder.Do(ctx, alice, bad); !errors.Is(err, domain.ErrInvalidOrder) || !errors.Is(err, domain.ErrInvalidSpec) {
			t.Fatalf("Reorder(%v) = %v, want ErrInvalidOrder", bad, err)
		}
	}
	if err := reorder.Do(ctx, alice, []domain.PresetID{"p3", "p1", "p2"}); err != nil {
		t.Fatal(err)
	}
	for restart := 0; restart < 2; restart++ {
		views, err := NewListAgents(fakePresets{e.w}, e.deployment(domain.AgentDefaults{})).Do(ctx, alice)
		if err != nil {
			t.Fatal(err)
		}
		var ids []domain.PresetID
		common := 0
		for _, v := range views {
			ids = append(ids, v.Ref.ID)
			if v.Ref.ID == "builtin:agent" {
				common++
			}
		}
		if common != 1 || !reflect.DeepEqual(ids[len(ids)-3:], []domain.PresetID{"p3", "p1", "p2"}) {
			t.Fatalf("restart %d: list = %v", restart, ids)
		}
	}
	p1, _ := fakePresets{e.w}.Get(ctx, "alice", "p1")
	if p1.Version() != 1 {
		t.Fatalf("reorder bumped the version: %d", p1.Version())
	}
}
