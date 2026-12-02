package app

import (
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// choiceOf: an inline agent is an agent-mode Spec of exactly its fields;
// a system prompt alone is a chat Spec; beside a preset or draft it is
// ignored; a bare preset passes through.
func TestChoiceOf(t *testing.T) {
	agent := &RunSelection{Inline: &InlineAgent{Instructions: "S", Tools: []string{}, Skills: []string{"k"}}}
	if c := choiceOf(*agent); c.Inline == nil || c.Inline.Mode != domain.ModeAgent || c.Inline.Instructions != "S" ||
		c.Inline.ToolGroups == nil || len(c.Inline.ToolGroups) != 0 || len(c.Inline.Skills) != 1 || c.PresetID != "" {
		t.Fatalf("inline = %+v", c)
	}
	if c := choiceOf(RunSelection{SystemPrompt: "P"}); c.Inline == nil || c.Inline.Mode != domain.ModeChat ||
		c.Inline.Instructions != "P" || len(c.Inline.ToolGroups) != 0 {
		t.Fatalf("prompt = %+v", c)
	}
	for _, sel := range []RunSelection{{PresetID: "p1", SystemPrompt: "P"}, {UseDraft: "t1", SystemPrompt: "P"}} {
		if c := choiceOf(sel); c.Inline != nil || c.PresetID != domain.PresetID(sel.PresetID) || c.UseDraft != sel.UseDraft {
			t.Fatalf("%+v = %+v", sel, c)
		}
	}
}

// Old runtime_agent_test "chat disables capabilities": a saved agent chosen
// in chat mode runs its prompt, model and thinking, a requested level
// still winning, with no tools, no skills and no agent id; its skills are
// not read.
func TestForRunChatPreset(t *testing.T) {
	e := newEnv()
	s := spec("A")
	s.Instructions = "saved prompt"
	e.create(t, "p1", s)
	u := &countingUser{fakeUser: e.user}
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u)
	off := kernel.ThinkingOff
	for _, c := range []struct {
		sel      RunSelection
		thinking kernel.ThinkingLevel
	}{
		{RunSelection{PresetID: "p1", Chat: true}, kernel.ThinkingHigh},
		{RunSelection{PresetID: "p1", Chat: true, Thinking: &off}, kernel.ThinkingOff},
	} {
		rc, err := r.ForRun(ctx, "alice", c.sel)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := DecodeRunConfig(rc.Body)
		if err != nil {
			t.Fatal(err)
		}
		if rc.Mode != domain.ModeChat || cfg.Source.ID != "" || cfg.Instructions != "saved prompt" || cfg.Model != "m1" ||
			cfg.Thinking != c.thinking || len(cfg.ToolGroups) != 0 || len(cfg.SkillNames) != 0 {
			t.Fatalf("%+v: config = %+v", c.sel, cfg)
		}
	}
	if u.lists != 0 {
		t.Fatalf("chat read the preset's skills: %d store calls", u.lists)
	}
}

// Old resolveRunConfig takes the saved agent's thinking only when the
// request leaves it unset: a requested "auto" is a choice and beats the
// saved level, as any other word does (code:agent#67).
func TestForRunRequestedThinkingBeatsSaved(t *testing.T) {
	e := newEnv()
	e.create(t, "p1", spec("A"))
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)
	auto, off := kernel.ThinkingAuto, kernel.ThinkingOff
	for _, c := range []struct {
		requested *kernel.ThinkingLevel
		want      kernel.ThinkingLevel
	}{{nil, kernel.ThinkingHigh}, {&auto, kernel.ThinkingAuto}, {&off, kernel.ThinkingOff}} {
		rc, err := r.ForRun(ctx, "alice", RunSelection{PresetID: "p1", Thinking: c.requested})
		if err != nil {
			t.Fatal(err)
		}
		if cfg, err := DecodeRunConfig(rc.Body); err != nil || cfg.Thinking != c.want {
			t.Fatalf("requested %v: thinking %q %v, want %q", c.requested, cfg.Thinking, err, c.want)
		}
	}
}

func TestForRunFreezesImageModelAndParams(t *testing.T) {
	e := newEnv()
	s := spec("Painter")
	s.ImageModel = "img-preset"
	e.create(t, "p1", s)
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)

	// Preset image_model carries through when request leaves it empty.
	rc, err := r.ForRun(ctx, "alice", RunSelection{PresetID: "p1"})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeRunConfig(rc.Body)
	if err != nil || cfg.ImageModel != "img-preset" || cfg.ImageParams != nil {
		t.Fatalf("preset cfg = %+v, %v", cfg, err)
	}

	// Request image_model & image_params override preset.
	params := &domain.ImageParams{AspectRatio: "1:1", Resolution: "4K", N: 3}
	rc, err = r.ForRun(ctx, "alice", RunSelection{PresetID: "p1", ImageModel: "img-override", ImageParams: params})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = DecodeRunConfig(rc.Body)
	if err != nil || cfg.ImageModel != "img-override" || cfg.ImageParams == nil || *cfg.ImageParams != *params {
		t.Fatalf("override cfg = %+v, %v", cfg, err)
	}
}
