package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

func (e *env) resolver() *ResolveRunConfig {
	return NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)
}

func TestSnapshotRoundTrip(t *testing.T) {
	cases := []domain.RunConfig{
		{},
		{
			Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Name: "Reviewer", Instructions: "be brief\n\"quoted\"",
			Model: "m1", Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent, ToolGroups: []string{"fs", "web"},
			SkillNames: []domain.SkillName{"pdf"},
		},
	}
	for i, c := range cases {
		b, err := EncodeRunConfig(c, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DecodeRunConfig(b)
		if err != nil || !reflect.DeepEqual(got, c) {
			t.Fatalf("case %d: round trip = %+v %v, want %+v", i, got, err, c)
		}
	}
	for _, bad := range []string{"", "{", `{"v":2}`, `{"model":"m"}`} {
		if _, err := DecodeRunConfig([]byte(bad)); !errors.Is(err, ErrInvalidSnapshot) {
			t.Fatalf("DecodeRunConfig(%q) = %v", bad, err)
		}
	}
}

// A snapshot an older release stored still decodes: a continue or wake
// reuses its run's snapshot, so an older version is upcast to the current
// one, and a version with no upcast is refused.
func TestSnapshotUpcast(t *testing.T) {
	stored := `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"model":"m1","thinking":"high","mode":"agent"}`
	want := domain.RunConfig{Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Model: "m1",
		Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent}
	if got, err := DecodeRunConfig([]byte(stored)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stored v1 = %+v, %v; want %+v", got, err, want)
	}
	upcasts[0] = func(b []byte) ([]byte, error) {
		return []byte(strings.Replace(string(b), `"v":0`, `"v":1`, 1)), nil
	}
	t.Cleanup(func() { delete(upcasts, 0) })
	old := strings.Replace(stored, `"v":1`, `"v":0`, 1)
	if got, err := DecodeRunConfig([]byte(old)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("upcast v0 = %+v, %v; want %+v", got, err, want)
	}
	if _, err := DecodeRunConfig([]byte(`{"v":-1}`)); !errors.Is(err, ErrInvalidSnapshot) {
		t.Fatalf("a version with no upcast: %v", err)
	}
}

func TestResolveRunConfig(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	r, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeRunConfig(r.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.SkillNames) != 1 || cfg.SkillNames[0] != "pdf" {
		t.Fatalf("SkillNames = %+v, want [pdf]", cfg.SkillNames)
	}
	if cfg.Model != "m1" || cfg.Thinking != "high" || cfg.Name != "A" ||
		cfg.Source != (domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1}) {
		t.Fatalf("cfg = %+v", cfg)
	}
	// m1 declares no input modalities, so it takes images.
	wantSel := tool.Selection{Mode: "agent", Groups: []string{"fs"}, Skills: []string{"pdf"}, MainAcceptsImages: true}
	if !reflect.DeepEqual(r.Selection, wantSel) {
		t.Fatalf("Selection = %+v, want %+v", r.Selection, wantSel)
	}
}

// A spec that sets no thinking level takes the model's default.
func TestResolveRunConfigModelDefaults(t *testing.T) {
	e := newEnv()
	e.models["m2"] = domain.ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{kernel.ThinkingLow, kernel.ThinkingHigh},
		ThinkingDefault: kernel.ThinkingHigh}
	s := spec("A")
	s.Model, s.Thinking = "m2", ""
	e.create(t, "p1", s)
	r, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeRunConfig(r.Snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Thinking != kernel.ThinkingHigh {
		t.Fatalf("cfg = %+v, want thinking high", cfg)
	}
}

// Compaction answers an overflow and needs no window (old behaviour): a
// model whose catalog entry declares none resolves like any other.
func TestResolveRunConfigNeedsNoWindow(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	off := kernel.ThinkingOff
	m := domain.CatalogModelID("nowindow")
	r, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Model: &m, Thinking: &off}})
	if err != nil {
		t.Fatal(err)
	}
	if cfg, err := DecodeRunConfig(r.Snapshot); err != nil || cfg.Model != "nowindow" {
		t.Fatalf("cfg = %+v, %v", cfg, err)
	}
}

func TestResolveRunConfigRejects(t *testing.T) {
	model := func(m domain.CatalogModelID) *domain.CatalogModelID { return &m }
	tools := func(gs ...string) *[]string { return &gs }
	skills := func(ks ...domain.SkillName) *[]domain.SkillName { return &ks }
	cases := []struct {
		name   string
		choice domain.AgentChoice
		ov     domain.RunOverrides
		setup  func(*env)
		want   error
	}{
		{"unknown model", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Model: model("ghost")}}, nil, errUnknownModel},
		{"builtin needs model", domain.AgentChoice{PresetID: "builtin:chat"}, domain.RunOverrides{}, nil, domain.ErrModelRequired},
		{"unknown preset", domain.AgentChoice{PresetID: "nope"}, domain.RunOverrides{}, nil, domain.ErrPresetNotFound},
		// Without deployment defaults no choice is still invalid.
		{"no choice", domain.AgentChoice{}, domain.RunOverrides{}, nil, domain.ErrInvalidSpec},
		{"inline and draft", domain.AgentChoice{UseDraft: "t1", Inline: &domain.Spec{}}, domain.RunOverrides{}, nil, domain.ErrInvalidSpec},
		{"inline as unknown preset", domain.AgentChoice{PresetID: "nope", Inline: &domain.Spec{Model: "m1"}}, domain.RunOverrides{}, nil, domain.ErrPresetNotFound},
		{"both choices", domain.AgentChoice{PresetID: "p1", UseDraft: "t1"}, domain.RunOverrides{}, nil, domain.ErrInvalidSpec},
		{"tools override without preset", domain.AgentChoice{}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{ToolGroups: tools("fs")}}, nil, domain.ErrInvalidSpec},
		{"skills override without preset", domain.AgentChoice{}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Skills: skills("pdf")}}, nil, domain.ErrInvalidSpec},
		{"tools override with inline", domain.AgentChoice{Inline: &domain.Spec{Mode: domain.ModeAgent, Model: "m1"}}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{ToolGroups: tools("fs")}}, nil, domain.ErrInvalidSpec},
		{"tools override with named inline", domain.AgentChoice{PresetID: "p1", Inline: &domain.Spec{Mode: domain.ModeAgent, Model: "m1"}}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{ToolGroups: tools("fs")}}, nil, domain.ErrInvalidSpec},
		{"skills override with draft", domain.AgentChoice{UseDraft: "t1"}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Skills: skills("pdf")}}, nil, domain.ErrInvalidSpec},
		{"skills override with preset and draft", domain.AgentChoice{PresetID: "p1", UseDraft: "t1"}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Skills: skills("pdf")}}, nil, domain.ErrInvalidSpec},
		{"no draft", domain.AgentChoice{UseDraft: "t9"}, domain.RunOverrides{}, nil, domain.ErrDraftNotFound},
		{"skill gone", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{}, func(e *env) {
			delete(e.global, "pdf")
			delete(e.user["alice"], "pdf")
		}, domain.ErrUnknownSkill},
		{"skill broken", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{}, func(e *env) { e.user["alice"]["pdf"] = "junk" }, domain.ErrSkillManifest},
		{"group removed", domain.AgentChoice{PresetID: "p1"}, domain.RunOverrides{}, func(e *env) { e.groups = fakeGroups{"web"} }, errUnknownGroup},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv()
			e.create(t, "p1", spec("A"))
			if c.setup != nil {
				c.setup(e)
			}
			_, err := e.resolver().Do(ctx, "alice", c.choice, c.ov)
			if !errors.Is(err, c.want) {
				t.Fatalf("Resolve = %v, want %v", err, c.want)
			}
		})
	}
}

func TestResolveRunConfigDraft(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	s := spec("A")
	s.Model, s.Instructions, s.Skills, s.ToolGroups = "", "from draft", nil, nil
	if _, err := e.edit("p1", s, 0); err != nil {
		t.Fatal(err)
	}
	delete(e.w.presets, presetKey{"alice", "p1"})
	m := domain.CatalogModelID("m1")
	r, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{UseDraft: "t1"}, domain.RunOverrides{PresetOverrides: domain.PresetOverrides{Model: &m}})
	if err != nil {
		t.Fatalf("draft with deleted base = %v", err)
	}
	cfg, _ := DecodeRunConfig(r.Snapshot)
	if cfg.Instructions != "from draft" || cfg.Source != (domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 1}) {
		t.Fatalf("cfg = %+v", cfg)
	}
	if _, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{UseDraft: "t1"}, domain.RunOverrides{}); !errors.Is(err, domain.ErrModelRequired) {
		t.Fatalf("draft without any model = %v", err)
	}
}

// The internal builtin:memory_maintenance preset ID must never appear in the
// public built-in catalog and must be refused by external ResolveRunConfig.
func TestBuiltinReservedMaintenancePresetNotPublicAndRejected(t *testing.T) {
	const reserved = domain.PresetID(domain.BuiltinPrefix + "memory_maintenance")
	if _, ok := domain.FindBuiltin(reserved); ok {
		t.Fatalf("FindBuiltin(%q) = true, want false", reserved)
	}
	e := newEnv()
	if _, err := e.resolver().Do(ctx, "alice", domain.AgentChoice{PresetID: reserved}, domain.RunOverrides{}); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("ResolveRunConfig(%q) err = %v, want ErrPresetNotFound", reserved, err)
	}
}
