package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func ptr[T any](v T) *T { return &v }

var caps = ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh}}

func userView(model CatalogModelID, th kernel.ThinkingLevel) PresetView {
	s := agentSpec()
	s.Model, s.Thinking = model, th
	return PresetView{Ref: PresetRef{RefUser, "p1", 4}, Spec: s}
}

func draftWith(t *testing.T, model CatalogModelID, th kernel.ThinkingLevel) *Draft {
	t.Helper()
	s := agentSpec()
	s.Model, s.Thinking, s.Instructions = model, th, "draft"
	d, _, err := StartDraft("o1", "t1", PresetRef{RefUser, "p1", 4}, s)
	if err != nil {
		t.Fatal(err)
	}
	return &d
}

func TestEffectivePrecedence(t *testing.T) {
	cases := []struct {
		name      string
		base      PresetView
		draft     *Draft
		ov        RunOverrides
		model     CatalogModelID
		thinking  kernel.ThinkingLevel
		instructs string
	}{
		{"preset only", userView("m1", "high"), nil, RunOverrides{}, "m1", "high", ""},
		{"draft wins", userView("m1", "high"), draftWith(t, "m2", "low"), RunOverrides{}, "m2", "low", "draft"},
		{"draft empty falls back", userView("m1", "high"), draftWith(t, "", ""), RunOverrides{}, "m1", "high", "draft"},
		{"override wins", userView("m1", "high"), draftWith(t, "m2", "low"), RunOverrides{PresetOverrides: PresetOverrides{Model: ptr[CatalogModelID]("m3"), Thinking: ptr(kernel.ThinkingMax)}}, "m3", "max", "draft"},
		{"empty override ignored", userView("m1", "high"), nil, RunOverrides{PresetOverrides: PresetOverrides{Model: ptr[CatalogModelID]("")}}, "m1", "high", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Effective(c.base, c.draft, c.ov)
			if s.Model != c.model || s.Thinking != c.thinking || s.Instructions != c.instructs {
				t.Fatalf("Effective = %+v", s)
			}
		})
	}
	if _, err := EffectiveModel(userView("", ""), nil, RunOverrides{}); !errors.Is(err, ErrModelRequired) {
		t.Fatalf("EffectiveModel = %v", err)
	}
}

func TestResolve(t *testing.T) {
	catalog := []Skill{{Name: "pdf", Description: "d", Source: SourceUser, Hash: "h1"}}
	builtin, _ := FindBuiltin("builtin:chat")
	cases := []struct {
		name    string
		base    PresetView
		draft   *Draft
		ov      RunOverrides
		caps    ModelCaps
		catalog []Skill
		want    error
	}{
		{"ok", userView("m1", "high"), nil, RunOverrides{}, caps, catalog, nil},
		{"no model", userView("", "high"), nil, RunOverrides{}, caps, catalog, ErrModelRequired},
		// The level is the choice; routing moves it onto the model's ladder.
		{"level off the ladder", userView("m1", "low"), nil, RunOverrides{}, caps, catalog, nil},
		{"explicit off without off", userView("m1", "off"), nil, RunOverrides{}, ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{"high"}, ThinkingDefault: "high"}, catalog, nil},
		{"unset thinking takes model default", userView("m1", ""), nil, RunOverrides{}, ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{"high"}, ThinkingDefault: "high"}, catalog, nil},
		{"no window needed", userView("m1", "high"), nil, RunOverrides{}, ModelCaps{ThinkingLevels: caps.ThinkingLevels}, catalog, nil},
		{"unknown skill", userView("m1", "high"), nil, RunOverrides{}, caps, nil, ErrUnknownSkill},
		{"builtin with override", builtin, nil, RunOverrides{PresetOverrides: PresetOverrides{Model: ptr[CatalogModelID]("m9")}}, caps, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Resolve(c.base, c.draft, c.ov, c.caps, c.catalog)
			if !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
				t.Fatalf("Resolve = %v, want %v", err, c.want)
			}
		})
	}
	cfg, err := Resolve(userView("m1", "high"), draftWith(t, "", ""), RunOverrides{}, caps, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Source != (PresetRef{RefDraft, "p1", 1}) || cfg.Name != "Helper" || cfg.Model != "m1" || cfg.Instructions != "draft" ||
		len(cfg.SkillNames) != 1 || cfg.SkillNames[0] != "pdf" {
		t.Fatalf("Resolve = %+v", cfg)
	}
	inlineCfg, err := Resolve(InlineView(Spec{Model: "m1"}), nil, RunOverrides{}, caps, nil)
	if err != nil || inlineCfg.Name != "" {
		t.Fatalf("inline Resolve = %+v, %v", inlineCfg, err)
	}
}

// Old resolveRunConfig in chat mode: a chosen agent keeps its instructions,
// model and thinking, an override still winning, and loses its tools,
// skills and identity; its skills are not looked up.
func TestResolveChatOverride(t *testing.T) {
	cases := []struct {
		name      string
		draft     *Draft
		ov        RunOverrides
		model     CatalogModelID
		thinking  kernel.ThinkingLevel
		instructs string
	}{
		{"preset", nil, RunOverrides{Chat: true}, "m1", "high", "saved"},
		{"draft", draftWith(t, "m2", "off"), RunOverrides{Chat: true}, "m2", "off", "draft"},
		{"override", nil, RunOverrides{PresetOverrides: PresetOverrides{Model: ptr[CatalogModelID]("m3"), Thinking: ptr(kernel.ThinkingOff)}, Chat: true}, "m3", "off", "saved"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			base := userView("m1", "high")
			base.Spec.Instructions = "saved"
			cfg, err := Resolve(base, c.draft, c.ov, caps, nil)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Mode != ModeChat || len(cfg.ToolGroups) != 0 || len(cfg.SkillNames) != 0 || cfg.Source != (PresetRef{Kind: RefInline}) ||
				cfg.Name != "" || cfg.Model != c.model || cfg.Thinking != c.thinking || cfg.Instructions != c.instructs {
				t.Fatalf("Resolve = %+v", cfg)
			}
		})
	}
}

func TestResolveThinkingPrecedence(t *testing.T) {
	catalog := []Skill{{Name: "pdf", Description: "d", Source: SourceUser, Hash: "h1"}}
	all := ModelCaps{ThinkingLevels: kernel.ThinkingLevels, ThinkingDefault: kernel.ThinkingHigh}
	cases := []struct {
		name  string
		base  PresetView
		draft *Draft
		ov    RunOverrides
		caps  ModelCaps
		want  kernel.ThinkingLevel
	}{
		{"model default", userView("m1", ""), nil, RunOverrides{}, all, kernel.ThinkingHigh},
		{"preset over default", userView("m1", "low"), nil, RunOverrides{}, all, kernel.ThinkingLow},
		{"draft over preset", userView("m1", "low"), draftWith(t, "", "max"), RunOverrides{}, all, kernel.ThinkingMax},
		{"override over draft", userView("m1", "low"), draftWith(t, "", "max"), RunOverrides{PresetOverrides: PresetOverrides{Thinking: ptr(kernel.ThinkingOff)}}, all, kernel.ThinkingOff},
		{"no default stays unset", userView("m1", ""), nil, RunOverrides{}, ModelCaps{ThinkingLevels: kernel.ThinkingLevels}, ""},
		{"a level off the ladder is kept for routing", userView("m1", "medium"), nil, RunOverrides{}, ModelCaps{ThinkingLevels: []kernel.ThinkingLevel{"low", "high"}}, kernel.ThinkingMedium},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg, err := Resolve(c.base, c.draft, c.ov, c.caps, catalog)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Thinking != c.want {
				t.Fatalf("Thinking = %q, want %q", cfg.Thinking, c.want)
			}
		})
	}
}

func TestResolveImageModelAndParams(t *testing.T) {
	base := userView("m1", "high")
	base.Spec.ImageModel = "img-preset"
	drSpec := agentSpec()
	drSpec.ImageModel = "img-draft"
	dr, _, err := StartDraft("o1", "t1", PresetRef{RefUser, "p1", 4}, drSpec)
	if err != nil {
		t.Fatal(err)
	}
	catalog := []Skill{{Name: "pdf", Description: "d", Source: SourceUser, Hash: "h1"}}

	// Draft overrides preset.
	cfg, err := Resolve(base, &dr, RunOverrides{}, caps, catalog)
	if err != nil || cfg.ImageModel != "img-draft" || cfg.ImageParams != nil {
		t.Fatalf("draft resolve = %+v, %v", cfg, err)
	}

	// Override wins over draft, and ImageParams are cloned.
	inParams := ImageParams{AspectRatio: "16:9", Resolution: "2K", Quality: "high", Background: "opaque", N: 2}
	cfg, err = Resolve(base, &dr, RunOverrides{PresetOverrides: PresetOverrides{ImageModel: ptr[CatalogModelID]("img-ov")}, ImageParams: &inParams}, caps, catalog)
	if err != nil {
		t.Fatal(err)
	}
	inParams.AspectRatio = "1:1"
	if cfg.ImageModel != "img-ov" || cfg.ImageParams == nil || cfg.ImageParams.AspectRatio != "16:9" || cfg.ImageParams.N != 2 {
		t.Fatalf("override resolve = %+v", cfg)
	}

	// Zero ImageParams stay nil; Chat override drops ImageModel but keeps ImageParams.
	zeroParams := ImageParams{}
	cfg, err = Resolve(base, &dr, RunOverrides{Chat: true, ImageParams: &zeroParams}, caps, nil)
	if err != nil || cfg.ImageModel != "" || cfg.ImageParams != nil {
		t.Fatalf("chat zero params = %+v, %v", cfg, err)
	}
	chatParams := ImageParams{AspectRatio: "3:4", N: 1}
	cfg, err = Resolve(base, &dr, RunOverrides{PresetOverrides: PresetOverrides{ImageModel: ptr[CatalogModelID]("img-ov")}, Chat: true, ImageParams: &chatParams}, caps, nil)
	if err != nil || cfg.ImageModel != "" || cfg.ImageParams == nil || *cfg.ImageParams != chatParams {
		t.Fatalf("chat with params = %+v, %v", cfg, err)
	}
}

// A run's model is shown by its catalog name, else its client key, else
// its catalog ID; clients key it by its client key, else its catalog ID.
func TestRunConfigModelNames(t *testing.T) {
	cases := []struct {
		facts     ModelFacts
		key, name string
	}{
		{ModelFacts{Key: "k1", Name: "Model One"}, "k1", "Model One"},
		{ModelFacts{Key: "k1"}, "k1", "k1"},
		{ModelFacts{}, "m1", "m1"},
	}
	for _, c := range cases {
		cfg := RunConfig{Model: "m1", ModelFacts: c.facts}
		if cfg.ModelKey() != c.key || cfg.ModelName() != c.name {
			t.Errorf("facts %+v name the model %q / %q, want %q / %q", c.facts, cfg.ModelKey(), cfg.ModelName(), c.key, c.name)
		}
	}
}
