package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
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
	imgOverride := "img-override"
	rc, err = r.ForRun(ctx, "alice", RunSelection{PresetID: "p1", ImageModel: &imgOverride, ImageParams: params})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err = DecodeRunConfig(rc.Body)
	if err != nil || cfg.ImageModel != "img-override" || cfg.ImageParams == nil || *cfg.ImageParams != *params {
		t.Fatalf("override cfg = %+v, %v", cfg, err)
	}
}

func TestRunSelectionWhitelistJSONContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "domain", "testdata", "run-overrides.json"))
	if err != nil {
		t.Fatalf("read run-overrides.json: %v", err)
	}
	var whitelist []string
	if err := json.Unmarshal(b, &whitelist); err != nil {
		t.Fatalf("unmarshal run-overrides.json: %v", err)
	}

	// Collect all JSON keys on RunSelection; every exported field must declare
	// an explicit, unique json tag so Go's field-name fallback cannot silently
	// accept untagged fields.
	rt := reflect.TypeOf(RunSelection{})
	jsonKeys := make(map[string]reflect.StructField, rt.NumField())
	for i := range rt.NumField() {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			t.Fatalf("RunSelection.%s must have an explicit json tag", f.Name)
		}
		if _, dup := jsonKeys[tag]; dup {
			t.Fatalf("RunSelection has duplicate json tag %q", tag)
		}
		jsonKeys[tag] = f
	}
	// Every whitelist key must exist as a RunSelection JSON tag, and the sparse
	// clearable fields (tools, skills, image_model, thinking) must be pointers.
	whitelistSet := make(map[string]bool, len(whitelist))
	for _, k := range whitelist {
		whitelistSet[k] = true
		f, ok := jsonKeys[k]
		if !ok {
			t.Fatalf("RunSelection missing whitelist JSON tag %q", k)
		}
		if k != "model" && f.Type.Kind() != reflect.Pointer {
			t.Fatalf("RunSelection.%s (%q) must be a pointer, got %s", f.Name, k, f.Type)
		}
	}
	// Every non-whitelist RunSelection JSON key must be one of the known
	// non-override selector / per-request fields — never preset-only fields
	// like instructions, description, name, or mode.
	knownNonOverride := map[string]bool{
		"preset_id":     true,
		"use_draft":     true,
		"image_params":  true,
		"inline":        true,
		"system_prompt": true,
		"chat":          true,
	}
	for k := range jsonKeys {
		if !whitelistSet[k] && !knownNonOverride[k] {
			t.Fatalf("RunSelection has unexpected JSON key %q not in whitelist or known selectors", k)
		}
	}

	// InlineAgent is the frozen legacy/compat inline agent shape; keep its JSON
	// key set exact so preset-only or ad-hoc override fields cannot sneak in.
	it := reflect.TypeOf(InlineAgent{})
	wantInline := map[string]bool{
		"instructions": true,
		"image_model":  true,
		"tools":        true,
		"skills":       true,
	}
	gotInline := make(map[string]bool, it.NumField())
	for i := range it.NumField() {
		f := it.Field(i)
		if !f.IsExported() {
			continue
		}
		tag, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if tag == "" || tag == "-" {
			t.Fatalf("InlineAgent.%s must have an explicit json tag", f.Name)
		}
		if gotInline[tag] {
			t.Fatalf("InlineAgent has duplicate json tag %q", tag)
		}
		gotInline[tag] = true
		if !wantInline[tag] {
			t.Fatalf("InlineAgent.%s (%q) is outside the fixed compat inline key set", f.Name, tag)
		}
	}
	for k := range wantInline {
		if !gotInline[k] {
			t.Fatalf("InlineAgent missing required compat json key %q", k)
		}
	}
}

func TestForRunWhitelistPerFieldFromJSON(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "domain", "testdata", "run-overrides.json"))
	if err != nil {
		t.Fatalf("read run-overrides.json: %v", err)
	}
	var whitelist []string
	if err := json.Unmarshal(b, &whitelist); err != nil {
		t.Fatalf("unmarshal run-overrides.json: %v", err)
	}

	e := newEnv()
	e.models["m2"] = m1
	s := spec("Designer")
	s.Description = "Keeps brand consistent"
	s.Instructions = "Always follow the design system."
	s.ImageModel = "img-preset"
	s.ToolGroups = []string{"fs", "web"}
	s.Skills = []domain.SkillName{"pdf"}
	e.create(t, "p1", s)
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)

	resolveJSON := func(t *testing.T, raw string) domain.RunConfig {
		t.Helper()
		var sel RunSelection
		if err := json.Unmarshal([]byte(raw), &sel); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		rc, err := r.ForRun(ctx, "alice", sel)
		if err != nil {
			t.Fatalf("ForRun(%s) = %v", raw, err)
		}
		cfg, err := DecodeRunConfig(rc.Body)
		if err != nil {
			t.Fatalf("DecodeRunConfig(%s) = %v", raw, err)
		}
		return cfg
	}

	baseCfg := resolveJSON(t, `{"preset_id":"p1"}`)

	samples := map[string]struct {
		raw       string
		cfgField  string
		wantValue any
	}{
		"model":       {`{"preset_id":"p1","model":"m2"}`, "Model", domain.CatalogModelID("m2")},
		"thinking":    {`{"preset_id":"p1","thinking":"off"}`, "Thinking", kernel.ThinkingOff},
		"tools":       {`{"preset_id":"p1","tools":["web"]}`, "ToolGroups", []string{"web"}},
		"skills":      {`{"preset_id":"p1","skills":["sql"]}`, "SkillNames", []domain.SkillName{"sql"}},
		"image_model": {`{"preset_id":"p1","image_model":"img-next"}`, "ImageModel", domain.CatalogModelID("img-next")},
	}
	if len(samples) != len(whitelist) {
		t.Fatalf("samples len = %d, run-overrides.json len = %d", len(samples), len(whitelist))
	}

	baseVal := reflect.ValueOf(baseCfg)
	cfgType := baseVal.Type()
	for _, key := range whitelist {
		tc, ok := samples[key]
		if !ok {
			t.Fatalf("samples missing whitelist key %q; add positive end-to-end coverage", key)
		}
		t.Run(key, func(t *testing.T) {
			gotCfg := resolveJSON(t, tc.raw)
			gotVal := reflect.ValueOf(gotCfg)
			for i := range cfgType.NumField() {
				fname := cfgType.Field(i).Name
				if fname == tc.cfgField {
					if !reflect.DeepEqual(gotVal.Field(i).Interface(), tc.wantValue) {
						t.Fatalf("key %q: RunConfig.%s = %#v, want %#v", key, fname, gotVal.Field(i).Interface(), tc.wantValue)
					}
					continue
				}
				if !reflect.DeepEqual(gotVal.Field(i).Interface(), baseVal.Field(i).Interface()) {
					t.Fatalf("key %q unexpectedly changed RunConfig.%s: got %#v, want %#v",
						key, fname, gotVal.Field(i).Interface(), baseVal.Field(i).Interface())
				}
			}
		})
	}
}

func TestForRunSparseOverridesFromJSON(t *testing.T) {
	e := newEnv()
	e.models["m2"] = m1
	s := spec("Designer")
	s.Description = "Keeps brand consistent"
	s.Instructions = "Always follow the design system."
	s.ImageModel = "img-preset"
	s.ToolGroups = []string{"fs", "web"}
	s.Skills = []domain.SkillName{"pdf"}
	e.create(t, "p1", s)
	u := &countingUser{fakeUser: e.user}
	r := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, u)

	resolveJSON := func(t *testing.T, raw string) (domain.RunConfig, error) {
		t.Helper()
		var sel RunSelection
		if err := json.Unmarshal([]byte(raw), &sel); err != nil {
			t.Fatalf("unmarshal %s: %v", raw, err)
		}
		rc, err := r.ForRun(ctx, "alice", sel)
		if err != nil {
			return domain.RunConfig{}, err
		}
		return DecodeRunConfig(rc.Body)
	}

	// Omitted fields and empty model/thinking inherit preset values without altering instructions or identity.
	for _, raw := range []string{`{"preset_id":"p1"}`, `{"preset_id":"p1","model":"","thinking":""}`} {
		cfg, err := resolveJSON(t, raw)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Name != "Designer" || cfg.Instructions != "Always follow the design system." ||
			cfg.Model != "m1" || cfg.ImageModel != "img-preset" || cfg.Thinking != kernel.ThinkingHigh ||
			!slices.Equal(cfg.ToolGroups, []string{"fs", "web"}) || !slices.Equal(cfg.SkillNames, []domain.SkillName{"pdf"}) {
			t.Fatalf("inherited (%s) cfg = %+v", raw, cfg)
		}
	}

	// Single-field override updates only that field and preserves instructions and other fields.
	cfg, err := resolveJSON(t, `{"preset_id":"p1","model":"m2","tools":["web"],"skills":["sql"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Instructions != "Always follow the design system." || cfg.Name != "Designer" ||
		cfg.Model != "m2" || cfg.ImageModel != "img-preset" || cfg.Thinking != kernel.ThinkingHigh ||
		!slices.Equal(cfg.ToolGroups, []string{"web"}) || !slices.Equal(cfg.SkillNames, []domain.SkillName{"sql"}) {
		t.Fatalf("partial override cfg = %+v", cfg)
	}

	// Explicit [] and "" clear tools, skills and image_model while preserving instructions.
	cfg, err = resolveJSON(t, `{"preset_id":"p1","tools":[],"skills":[],"image_model":""}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Instructions != "Always follow the design system." || cfg.ImageModel != "" ||
		len(cfg.ToolGroups) != 0 || len(cfg.SkillNames) != 0 || cfg.Model != "m1" {
		t.Fatalf("cleared cfg = %+v", cfg)
	}

	// chat: true clears tools, skills and image_model even if overrides were passed, without loading user skills.
	listsBefore := u.lists
	cfg, err = resolveJSON(t, `{"preset_id":"p1","chat":true,"tools":["web"],"skills":["pdf"],"image_model":"img-ov"}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Mode != domain.ModeChat || cfg.Instructions != "Always follow the design system." ||
		cfg.ImageModel != "" || len(cfg.ToolGroups) != 0 || len(cfg.SkillNames) != 0 || u.lists != listsBefore {
		t.Fatalf("chat override cfg = %+v (skill lists %d -> %d)", cfg, listsBefore, u.lists)
	}

	// Tools or skills overrides are rejected without preset_id or alongside inline / use_draft.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"tools without preset_id", `{"model":"m1","tools":["fs"]}`},
		{"skills without preset_id", `{"model":"m1","skills":["pdf"]}`},
		{"tools with inline", `{"preset_id":"p1","inline":{"instructions":"x","tools":["fs"],"skills":[]},"tools":["web"]}`},
		{"skills with inline", `{"preset_id":"p1","inline":{"instructions":"x","tools":[],"skills":[]},"skills":["pdf"]}`},
		{"tools with use_draft", `{"use_draft":"t1","tools":["fs"]}`},
		{"skills with preset_id and use_draft", `{"preset_id":"p1","use_draft":"t1","skills":["pdf"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resolveJSON(t, tc.raw); !errors.Is(err, domain.ErrInvalidSpec) {
				t.Fatalf("ForRun(%s) = %v, want ErrInvalidSpec", tc.raw, err)
			}
		})
	}

	// Inline with image_model continues to work for backward compatibility.
	cfg, err = resolveJSON(t, `{"model":"m1","image_model":"img-ov","inline":{"instructions":"artist","tools":["fs"],"skills":[]}}`)
	if err != nil || cfg.ImageModel != "img-ov" || cfg.Instructions != "artist" {
		t.Fatalf("inline with image_model = %+v, %v", cfg, err)
	}
}
