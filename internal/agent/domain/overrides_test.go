package domain

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func readOverrideWhitelist(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "run-overrides.json"))
	if err != nil {
		t.Fatalf("read run-overrides.json: %v", err)
	}
	var keys []string
	if err := json.Unmarshal(b, &keys); err != nil {
		t.Fatalf("unmarshal run-overrides.json: %v", err)
	}
	return keys
}

// whitelistSpecFields maps each shared contract key in testdata/run-overrides.json
// to the Go field name on Spec and PresetOverrides.
var whitelistSpecFields = map[string]string{
	"model":       "Model",
	"thinking":    "Thinking",
	"tools":       "ToolGroups",
	"skills":      "Skills",
	"image_model": "ImageModel",
}

func TestOverrideWhitelistContract(t *testing.T) {
	keys := readOverrideWhitelist(t)
	if len(keys) != len(whitelistSpecFields) {
		t.Fatalf("whitelist len = %d (%v), want %d", len(keys), keys, len(whitelistSpecFields))
	}
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		field, ok := whitelistSpecFields[k]
		if !ok {
			t.Fatalf("unexpected whitelist key %q", k)
		}
		allowed[field] = true
	}

	poType := reflect.TypeOf(PresetOverrides{})
	if poType.NumField() != len(allowed) {
		t.Fatalf("PresetOverrides has %d fields, whitelist has %d", poType.NumField(), len(allowed))
	}
	for i := range poType.NumField() {
		f := poType.Field(i)
		if !allowed[f.Name] {
			t.Fatalf("PresetOverrides field %q is not in run-overrides.json whitelist", f.Name)
		}
		if f.Type.Kind() != reflect.Pointer {
			t.Fatalf("PresetOverrides.%s must be a pointer for sparse override semantics, got %s", f.Name, f.Type)
		}
	}

	// RunOverrides must embed PresetOverrides and add only per-request fields
	// (ImageParams, Chat), blocking any parallel bypass field.
	roType := reflect.TypeOf(RunOverrides{})
	wantRunFields := map[string]bool{
		"PresetOverrides": true,
		"ImageParams":     true,
		"Chat":            true,
	}
	if roType.NumField() != len(wantRunFields) {
		t.Fatalf("RunOverrides has %d fields, want %d (%v)", roType.NumField(), len(wantRunFields), wantRunFields)
	}
	for i := range roType.NumField() {
		f := roType.Field(i)
		if !wantRunFields[f.Name] {
			t.Fatalf("unexpected RunOverrides field %q", f.Name)
		}
		if f.Name == "PresetOverrides" && (!f.Anonymous || f.Type != poType) {
			t.Fatalf("RunOverrides.PresetOverrides must anonymously embed PresetOverrides, got %+v", f)
		}
	}
}

// Property test: across Effective (inheritance, per-field override, full
// override, explicit clear, and Chat=true) and ApplyOverrides (inheritance,
// per-field override, full override, explicit clear, and optional name), every
// Spec field outside the expected change set — including any future Spec field —
// must remain byte-for-byte identical to baseSpec.
func TestOverridesPreserveAllNonWhitelistSpecFields(t *testing.T) {
	keys := readOverrideWhitelist(t)
	allowed := make(map[string]bool, len(keys))
	for _, k := range keys {
		field, ok := whitelistSpecFields[k]
		if !ok {
			t.Fatalf("unmapped whitelist key %q", k)
		}
		allowed[field] = true
	}

	baseSpec := Spec{
		Name:           "Architect",
		Description:    "Reviews system designs",
		Instructions:   "Keep the architecture clean.",
		Model:          "model-base",
		ImageModel:     "img-base",
		Thinking:       kernel.ThinkingHigh,
		Mode:           ModeAgent,
		ToolGroups:     []string{"fs", "web"},
		Skills:         []SkillName{"pdf"},
		MemorySections: []string{"work"},
		EnvPolicy:      EnvPolicyIsolated,
		DefaultLockEnv: true,
	}
	// Ensure every field of Spec is populated so future Spec additions cannot
	// silently compare zero == zero.
	bv := reflect.ValueOf(baseSpec)
	bt := bv.Type()
	for i := range bt.NumField() {
		if bv.Field(i).IsZero() {
			t.Fatalf("baseSpec.%s is zero; populate every Spec field in this property test", bt.Field(i).Name)
		}
	}

	assertOnlyAllowedChanged := func(t *testing.T, label string, got Spec, mayChange map[string]bool) {
		t.Helper()
		gv := reflect.ValueOf(got)
		for i := range bt.NumField() {
			name := bt.Field(i).Name
			if mayChange[name] {
				continue
			}
			if !reflect.DeepEqual(gv.Field(i).Interface(), bv.Field(i).Interface()) {
				t.Fatalf("%s mutated protected Spec.%s: got %#v, want %#v",
					label, name, gv.Field(i).Interface(), bv.Field(i).Interface())
			}
		}
	}

	baseView := PresetView{Ref: PresetRef{Kind: RefUser, ID: "p1", Version: 3}, Spec: baseSpec}
	emptyTools := []string{}
	emptySkills := []SkillName{}
	newTools := []string{"shell"}
	newSkills := []SkillName{"sql"}

	singleFieldSamples := map[string]struct {
		ov   PresetOverrides
		want any
	}{
		"model":       {PresetOverrides{Model: ptr[CatalogModelID]("model-next")}, CatalogModelID("model-next")},
		"image_model": {PresetOverrides{ImageModel: ptr[CatalogModelID]("img-next")}, CatalogModelID("img-next")},
		"thinking":    {PresetOverrides{Thinking: ptr(kernel.ThinkingLow)}, kernel.ThinkingLow},
		"tools":       {PresetOverrides{ToolGroups: &newTools}, newTools},
		"skills":      {PresetOverrides{Skills: &newSkills}, newSkills},
	}
	if len(singleFieldSamples) != len(keys) {
		t.Fatalf("singleFieldSamples len = %d, whitelist len = %d", len(singleFieldSamples), len(keys))
	}

	// Verify PresetOverrides.IsEmpty on zero vs every single-field override.
	if !(PresetOverrides{}).IsEmpty() {
		t.Fatal("zero PresetOverrides must report IsEmpty() == true")
	}
	for _, k := range keys {
		sample, ok := singleFieldSamples[k]
		if !ok {
			t.Fatalf("singleFieldSamples missing whitelist key %q", k)
		}
		if sample.ov.IsEmpty() {
			t.Fatalf("PresetOverrides for %q reported IsEmpty() == true", k)
		}
	}

	// Per-field Effective & ApplyOverrides: only the target field changes.
	preset, _, err := NewPreset("owner-1", "p1", baseSpec)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		field := whitelistSpecFields[k]
		sample := singleFieldSamples[k]
		onlyTarget := map[string]bool{field: true}

		t.Run("Effective/single/"+k, func(t *testing.T) {
			got := Effective(baseView, nil, RunOverrides{PresetOverrides: sample.ov})
			assertOnlyAllowedChanged(t, "Effective/"+k, got, onlyTarget)
			gotVal := reflect.ValueOf(got).FieldByName(field).Interface()
			if !reflect.DeepEqual(gotVal, sample.want) {
				t.Fatalf("Effective/%s: Spec.%s = %#v, want %#v", k, field, gotVal, sample.want)
			}
		})
		t.Run("ApplyOverrides/single/"+k, func(t *testing.T) {
			next, _, err := preset.ApplyOverrides(sample.ov, nil)
			if err != nil {
				t.Fatalf("ApplyOverrides/%s = %v", k, err)
			}
			assertOnlyAllowedChanged(t, "ApplyOverrides/"+k, next.Spec(), onlyTarget)
			gotVal := reflect.ValueOf(next.Spec()).FieldByName(field).Interface()
			if !reflect.DeepEqual(gotVal, sample.want) {
				t.Fatalf("ApplyOverrides/%s: Spec.%s = %#v, want %#v", k, field, gotVal, sample.want)
			}
		})
	}

	// Effective aggregate cases including inheritance, full override, explicit clear, and Chat=true.
	chatOnly := map[string]bool{"Mode": true, "ToolGroups": true, "Skills": true, "ImageModel": true, "MemorySections": true}
	chatWithModel := map[string]bool{"Mode": true, "ToolGroups": true, "Skills": true, "ImageModel": true, "MemorySections": true, "Model": true, "Thinking": true}
	runCases := []struct {
		name      string
		ov        RunOverrides
		mayChange map[string]bool
	}{
		{"inherit all nil", RunOverrides{}, nil},
		{"replace all whitelist fields", RunOverrides{
			PresetOverrides: PresetOverrides{
				Model:      ptr[CatalogModelID]("model-next"),
				ImageModel: ptr[CatalogModelID]("img-next"),
				Thinking:   ptr(kernel.ThinkingLow),
				ToolGroups: &newTools,
				Skills:     &newSkills,
			},
			ImageParams: &ImageParams{AspectRatio: "16:9", N: 2},
		}, allowed},
		{"clear image_model tools skills", RunOverrides{
			PresetOverrides: PresetOverrides{
				ImageModel: ptr[CatalogModelID](""),
				ToolGroups: &emptyTools,
				Skills:     &emptySkills,
			},
		}, map[string]bool{"ImageModel": true, "ToolGroups": true, "Skills": true}},
		{"chat=true alone preserves name description instructions model thinking", RunOverrides{Chat: true}, chatOnly},
		{"chat=true with overrides preserves name description instructions", RunOverrides{
			PresetOverrides: PresetOverrides{
				Model:      ptr[CatalogModelID]("model-next"),
				ImageModel: ptr[CatalogModelID]("img-next"),
				Thinking:   ptr(kernel.ThinkingLow),
				ToolGroups: &newTools,
				Skills:     &newSkills,
			},
			Chat: true,
		}, chatWithModel},
	}
	for _, tc := range runCases {
		t.Run("Effective/"+tc.name, func(t *testing.T) {
			got := Effective(baseView, nil, tc.ov)
			assertOnlyAllowedChanged(t, "Effective", got, tc.mayChange)
			if tc.ov.Chat {
				if got.Mode != ModeChat || got.ImageModel != "" || len(got.ToolGroups) != 0 || len(got.Skills) != 0 || len(got.MemorySections) != 0 {
					t.Fatalf("Chat=true did not clear mode/tools/skills/image_model/memory_sections: %+v", got)
				}
			}
		})
	}

	// ApplyOverrides aggregate cases including inheritance, full override, clear, and optional name.
	renamed := "Architect V2"
	allowedPlusName := make(map[string]bool, len(allowed)+1)
	for k := range allowed {
		allowedPlusName[k] = true
	}
	allowedPlusName["Name"] = true

	presetCases := []struct {
		name      string
		ov        PresetOverrides
		rename    *string
		mayChange map[string]bool
	}{
		{"inherit all nil", PresetOverrides{}, nil, nil},
		{"rename only", PresetOverrides{}, &renamed, map[string]bool{"Name": true}},
		{"rename with model override", PresetOverrides{Model: ptr[CatalogModelID]("model-next")}, &renamed, map[string]bool{"Name": true, "Model": true}},
		{"replace all whitelist fields", PresetOverrides{
			Model:      ptr[CatalogModelID]("model-next"),
			ImageModel: ptr[CatalogModelID]("img-next"),
			Thinking:   ptr(kernel.ThinkingLow),
			ToolGroups: &newTools,
			Skills:     &newSkills,
		}, nil, allowed},
		{"replace all whitelist fields with rename", PresetOverrides{
			Model:      ptr[CatalogModelID]("model-next"),
			ImageModel: ptr[CatalogModelID]("img-next"),
			Thinking:   ptr(kernel.ThinkingLow),
			ToolGroups: &newTools,
			Skills:     &newSkills,
		}, &renamed, allowedPlusName},
		{"clear all whitelist fields", PresetOverrides{
			Model:      ptr[CatalogModelID](""),
			ImageModel: ptr[CatalogModelID](""),
			Thinking:   ptr(kernel.ThinkingLevel("")),
			ToolGroups: &emptyTools,
			Skills:     &emptySkills,
		}, nil, allowed},
	}
	for _, tc := range presetCases {
		t.Run("ApplyOverrides/"+tc.name, func(t *testing.T) {
			next, _, err := preset.ApplyOverrides(tc.ov, tc.rename)
			if err != nil {
				t.Fatalf("ApplyOverrides = %v", err)
			}
			assertOnlyAllowedChanged(t, "ApplyOverrides", next.Spec(), tc.mayChange)
			if tc.rename != nil && next.Spec().Name != *tc.rename {
				t.Fatalf("Name = %q, want %q", next.Spec().Name, *tc.rename)
			}
		})
	}
}

func TestPresetApplyOverrides(t *testing.T) {
	baseSpec := Spec{
		Name:         "Original",
		Description:  "Original desc",
		Instructions: "System instructions",
		Model:        "m1",
		ImageModel:   "img1",
		Thinking:     kernel.ThinkingHigh,
		Mode:         ModeAgent,
		ToolGroups:   []string{"fs", "web"},
		Skills:       []SkillName{"pdf"},
	}
	p, _, err := NewPreset("o1", "p1", baseSpec)
	if err != nil {
		t.Fatal(err)
	}

	// Partial override updates only supplied fields + optional name and bumps version.
	tools := []string{"web"}
	skills := []SkillName{"sql"}
	renamed := "Renamed"
	next, ev, err := p.ApplyOverrides(PresetOverrides{
		Model:      ptr[CatalogModelID]("m2"),
		ImageModel: ptr[CatalogModelID](""),
		Thinking:   ptr(kernel.ThinkingOff),
		ToolGroups: &tools,
		Skills:     &skills,
	}, &renamed)
	if err != nil {
		t.Fatalf("ApplyOverrides = %v", err)
	}
	if next.Version() != 2 || p.Version() != 1 || ev.Owner != "o1" {
		t.Fatalf("version/event = (%d, orig %d, %+v)", next.Version(), p.Version(), ev)
	}
	// Mutating caller slices after ApplyOverrides must not leak into preset.
	tools[0] = "mutated"
	skills[0] = "mutated"
	got := next.Spec()
	if got.Name != "Renamed" || got.Description != "Original desc" || got.Instructions != "System instructions" ||
		got.Mode != ModeAgent || got.Model != "m2" || got.ImageModel != "" || got.Thinking != kernel.ThinkingOff ||
		!slices.Equal(got.ToolGroups, []string{"web"}) || !slices.Equal(got.Skills, []SkillName{"sql"}) {
		t.Fatalf("Spec = %+v", got)
	}

	// Explicit empty slices clear tools and skills; nil inherits.
	emptyTools := []string{}
	emptySkills := []SkillName{}
	cleared, _, err := next.ApplyOverrides(PresetOverrides{ToolGroups: &emptyTools, Skills: &emptySkills}, nil)
	if err != nil {
		t.Fatalf("clear overrides = %v", err)
	}
	if len(cleared.Spec().ToolGroups) != 0 || len(cleared.Spec().Skills) != 0 || cleared.Spec().Model != "m2" {
		t.Fatalf("cleared Spec = %+v", cleared.Spec())
	}

	// Validation errors.
	chatPreset, _, err := NewPreset("o1", "p-chat", Spec{Name: "Chatty", Mode: ModeChat})
	if err != nil {
		t.Fatal(err)
	}
	badTools := []string{"fs", "fs"}
	oneTool := []string{"fs"}
	badSkill := []SkillName{""}
	emptyName := ""
	for _, tc := range []struct {
		name   string
		preset Preset
		ov     PresetOverrides
		rename *string
		want   error
	}{
		{"empty name", p, PresetOverrides{}, &emptyName, ErrInvalidSpec},
		{"invalid thinking", p, PresetOverrides{Thinking: ptr(kernel.ThinkingLevel("Bad Level"))}, nil, ErrInvalidSpec},
		{"duplicate tool", p, PresetOverrides{ToolGroups: &badTools}, nil, ErrInvalidSpec},
		{"empty skill", p, PresetOverrides{Skills: &badSkill}, nil, ErrInvalidSpec},
		{"chat mode with tools", chatPreset, PresetOverrides{ToolGroups: &oneTool}, nil, ErrModeConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.preset.ApplyOverrides(tc.ov, tc.rename); !errors.Is(err, tc.want) {
				t.Fatalf("ApplyOverrides = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestEffectiveSparseOverrides(t *testing.T) {
	base := userView("m1", kernel.ThinkingHigh)
	base.Spec.ImageModel = "img-preset"
	base.Spec.Instructions = "saved prompt"
	base.Spec.ToolGroups = []string{"fs", "web"}
	base.Spec.Skills = []SkillName{"pdf"}

	// Nil pointers inherit preset values.
	inherited := Effective(base, nil, RunOverrides{})
	if inherited.ImageModel != "img-preset" || !slices.Equal(inherited.ToolGroups, []string{"fs", "web"}) ||
		!slices.Equal(inherited.Skills, []SkillName{"pdf"}) {
		t.Fatalf("inherited = %+v", inherited)
	}

	// Non-nil slices and image_model replace; caller slice mutation does not leak.
	tools := []string{"web"}
	skills := []SkillName{"sql"}
	replaced := Effective(base, nil, RunOverrides{
		PresetOverrides: PresetOverrides{
			ImageModel: ptr[CatalogModelID]("img-ov"),
			ToolGroups: &tools,
			Skills:     &skills,
		},
	})
	tools[0] = "mutated"
	skills[0] = "mutated"
	if replaced.ImageModel != "img-ov" || !slices.Equal(replaced.ToolGroups, []string{"web"}) ||
		!slices.Equal(replaced.Skills, []SkillName{"sql"}) || replaced.Instructions != "saved prompt" {
		t.Fatalf("replaced = %+v", replaced)
	}

	// Non-nil empty slices and empty image_model explicitly clear preset values.
	emptyTools := []string{}
	emptySkills := []SkillName{}
	cleared := Effective(base, nil, RunOverrides{
		PresetOverrides: PresetOverrides{
			ImageModel: ptr[CatalogModelID](""),
			ToolGroups: &emptyTools,
			Skills:     &emptySkills,
		},
	})
	if cleared.ImageModel != "" || len(cleared.ToolGroups) != 0 || len(cleared.Skills) != 0 {
		t.Fatalf("cleared = %+v", cleared)
	}

	// Chat: true clears tools, skills and image_model even if overrides were given.
	chatTools := []string{"web"}
	chatSkills := []SkillName{"pdf"}
	asChat := Effective(base, nil, RunOverrides{
		PresetOverrides: PresetOverrides{
			ImageModel: ptr[CatalogModelID]("img-ov"),
			ToolGroups: &chatTools,
			Skills:     &chatSkills,
		},
		Chat: true,
	})
	if asChat.Mode != ModeChat || asChat.ImageModel != "" || len(asChat.ToolGroups) != 0 || len(asChat.Skills) != 0 {
		t.Fatalf("chat = %+v", asChat)
	}
}
