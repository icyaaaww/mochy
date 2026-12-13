package domain

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestModelBundleApplyAndValidation(t *testing.T) {
	t.Cleanup(func() { liveBundle.Store(embeddedBundle) })

	origCount := len(BuiltinModels())
	if origCount == 0 {
		t.Fatal("embedded model bundle is empty")
	}

	// Invalid bundles are rejected and leave the active bundle unchanged.
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"bad json", `{`},
		{"bad version", `{"version":2,"catalog":[{"id":"a","name":"A"}]}`},
		{"empty catalog", `{"version":1,"catalog":[]}`},
		{"duplicate id", `{"version":1,"catalog":[{"id":"a","name":"A"},{"id":"a","name":"A2"}]}`},
		{"negative window", `{"version":1,"catalog":[{"id":"a","name":"A","context_window":-1}]}`},
		{"bad regex", `{"version":1,"catalog":[{"id":"a","name":"A"}],"thinking_families":[{"name":"x","pattern":"[","official":["low"]}]}`},
		{"bad thinking level", `{"version":1,"catalog":[{"id":"a","name":"A"}],"thinking_families":[{"name":"x","pattern":"a","official":["bogus"]}]}`},
		{"bad image spec", `{"version":1,"catalog":[{"id":"a","name":"A"}],"image_specs":{"a":{"modalities":{"out":["image"]},"resolutions":["99K"]}}}`},
	} {
		if err := ApplyModelBundle([]byte(tc.raw)); err == nil {
			t.Errorf("%s: want error, got nil", tc.name)
		}
		if len(BuiltinModels()) != origCount {
			t.Fatalf("%s: active bundle mutated on error", tc.name)
		}
	}

	// Valid bundle atomically swaps catalog, thinking families, and image specs.
	next := `{
		"version": 1,
		"catalog": [
			{"id": "nova-1", "name": "Nova 1", "description": "Next gen", "context_window": 200000},
			{"id": "nova-img", "name": "Nova Img", "description": "Image model", "context_window": 0}
		],
		"thinking_families": [
			{"name": "nova", "pattern": "^nova-", "official": ["low", "high"]}
		],
		"image_specs": {
			"nova-img": {
				"modalities": {"in": ["text"], "out": ["image"]},
				"supports_tools": false,
				"aspect_ratios": ["1:1", "16:9"],
				"resolutions": ["1K", "2K"],
				"max_n": 2,
				"max_input_images": 0
			}
		}
	}`
	if err := ApplyModelBundle([]byte(next)); err != nil {
		t.Fatalf("ApplyModelBundle valid: %v", err)
	}

	models := BuiltinModels()
	if len(models) != 2 || models[0].ID != "nova-1" || models[0].ContextWindow != 200000 {
		t.Fatalf("BuiltinModels() = %+v", models)
	}
	f, ok := FamilyOf("nova-1")
	if !ok || f.Name != "nova" || !slices.Equal(f.Official(), []kernel.ThinkingLevel{kernel.ThinkingLow, kernel.ThinkingHigh}) {
		t.Fatalf("FamilyOf(nova-1) = %+v %v", f, ok)
	}
	eff := EffectiveCapabilities("nova-img", Capabilities{})
	if !eff.IsPureImage() || eff.Image == nil || eff.Image.MaxN != 2 || eff.ToolsSupported() {
		t.Fatalf("EffectiveCapabilities(nova-img) = %+v", eff)
	}

	liveBundle.Store(embeddedBundle)
	if len(BuiltinModels()) != origCount {
		t.Fatalf("restoring embedded bundle failed")
	}
}
