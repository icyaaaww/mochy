package httpapi

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

func TestPatchAgentReqWhitelistContract(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "domain", "testdata", "run-overrides.json"))
	if err != nil {
		t.Fatalf("read run-overrides.json: %v", err)
	}
	var whitelist []string
	if err := json.Unmarshal(b, &whitelist); err != nil {
		t.Fatalf("unmarshal run-overrides.json: %v", err)
	}

	want := map[string]bool{
		"version": true,
		"name":    true,
	}
	for _, k := range whitelist {
		want[k] = true
	}

	rt := reflect.TypeOf(patchAgentReq{})
	got := make(map[string]bool, rt.NumField())
	for i := range rt.NumField() {
		f := rt.Field(i)
		key, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if key == "" || key == "-" {
			t.Fatalf("patchAgentReq.%s missing json tag", f.Name)
		}
		if got[key] {
			t.Fatalf("duplicate json tag %q on patchAgentReq", key)
		}
		got[key] = true
		if !want[key] {
			t.Fatalf("patchAgentReq.%s (%q) is not in whitelist U {version, name}", f.Name, key)
		}
		if key == "version" {
			if f.Type.Kind() != reflect.Int64 {
				t.Fatalf("patchAgentReq.Version must be int64, got %s", f.Type)
			}
		} else if f.Type.Kind() != reflect.Pointer {
			t.Fatalf("patchAgentReq.%s (%q) must be a pointer, got %s", f.Name, key, f.Type)
		}
	}
	for k := range want {
		if !got[k] {
			t.Fatalf("patchAgentReq missing required key %q", k)
		}
	}
}

func TestPatchAgentReqWhitelistPerFieldFromJSON(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "domain", "testdata", "run-overrides.json"))
	if err != nil {
		t.Fatalf("read run-overrides.json: %v", err)
	}
	var whitelist []string
	if err := json.Unmarshal(b, &whitelist); err != nil {
		t.Fatalf("unmarshal run-overrides.json: %v", err)
	}

	baseSpec := domain.Spec{
		Name:         "Architect",
		Description:  "Reviews architecture",
		Instructions: "Keep boundaries strict.",
		Model:        "mdl_base",
		ImageModel:   "mdl_img_base",
		Thinking:     kernel.ThinkingHigh,
		Mode:         domain.ModeAgent,
		ToolGroups:   []string{"fs", "web"},
		Skills:       []domain.SkillName{"pdf"},
	}
	basePreset, _, err := domain.NewPreset("o1", "p1", baseSpec)
	if err != nil {
		t.Fatal(err)
	}
	entries := []modelapp.ModelEntry{
		{ID: "mdl_next", Key: "gpt-next", Name: "GPT Next"},
		{ID: "mdl_img_next", Key: "img-next", Name: "Image Next"},
	}

	samples := map[string]struct {
		raw       string
		specField string
		wantValue any
	}{
		"model":       {`{"version":1,"model":"GPT Next"}`, "Model", domain.CatalogModelID("mdl_next")},
		"thinking":    {`{"version":1,"thinking":"off"}`, "Thinking", kernel.ThinkingOff},
		"tools":       {`{"version":1,"tools":["web"]}`, "ToolGroups", []string{"web"}},
		"skills":      {`{"version":1,"skills":["sql"]}`, "Skills", []domain.SkillName{"sql"}},
		"image_model": {`{"version":1,"image_model":"Image Next"}`, "ImageModel", domain.CatalogModelID("mdl_img_next")},
	}
	if len(samples) != len(whitelist) {
		t.Fatalf("samples len = %d, run-overrides.json len = %d", len(samples), len(whitelist))
	}

	baseVal := reflect.ValueOf(baseSpec)
	specType := baseVal.Type()
	for _, key := range whitelist {
		tc, ok := samples[key]
		if !ok {
			t.Fatalf("samples missing whitelist key %q; add positive PATCH DTO coverage", key)
		}
		t.Run(key, func(t *testing.T) {
			var req patchAgentReq
			dec := json.NewDecoder(bytes.NewReader([]byte(tc.raw)))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&req); err != nil {
				t.Fatalf("decode %s: %v", tc.raw, err)
			}
			ov := req.overrides(entries)
			if ov.IsEmpty() {
				t.Fatalf("key %q produced empty PresetOverrides", key)
			}
			next, _, err := basePreset.ApplyOverrides(ov, req.Name)
			if err != nil {
				t.Fatalf("ApplyOverrides(%s) = %v", tc.raw, err)
			}
			gotVal := reflect.ValueOf(next.Spec())
			for i := range specType.NumField() {
				fname := specType.Field(i).Name
				if fname == tc.specField {
					if !reflect.DeepEqual(gotVal.Field(i).Interface(), tc.wantValue) {
						t.Fatalf("key %q: Spec.%s = %#v, want %#v", key, fname, gotVal.Field(i).Interface(), tc.wantValue)
					}
					continue
				}
				if !reflect.DeepEqual(gotVal.Field(i).Interface(), baseVal.Field(i).Interface()) {
					t.Fatalf("key %q unexpectedly changed Spec.%s: got %#v, want %#v",
						key, fname, gotVal.Field(i).Interface(), baseVal.Field(i).Interface())
				}
			}
		})
	}

	// JSON null decodes as nil (inherit), resulting in an empty PresetOverrides.
	var nullReq patchAgentReq
	if err := json.Unmarshal([]byte(`{"version":1,"model":null,"image_model":null,"thinking":null,"tools":null,"skills":null}`), &nullReq); err != nil {
		t.Fatal(err)
	}
	if !nullReq.overrides(entries).IsEmpty() {
		t.Fatalf("JSON null fields did not decode to empty overrides: %+v", nullReq.overrides(entries))
	}
}

func TestSpecJSONEnvPolicyRoundTrip(t *testing.T) {
	in := domain.Spec{Name: "Untrusted", Mode: domain.ModeAgent, EnvPolicy: domain.EnvPolicyIsolated}
	wire := specOut(in, nil, nil)
	if wire.EnvPolicy != domain.EnvPolicyIsolated {
		t.Fatalf("specOut EnvPolicy = %q, want %q", wire.EnvPolicy, domain.EnvPolicyIsolated)
	}
	b, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	var decoded specJSON
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	got := decoded.spec(nil)
	if got.EnvPolicy != domain.EnvPolicyIsolated {
		t.Fatalf("round-trip EnvPolicy = %q, want %q", got.EnvPolicy, domain.EnvPolicyIsolated)
	}
	// Empty env_policy is omitted from wire JSON.
	defWire := specOut(domain.Spec{Name: "Default", Mode: domain.ModeAgent}, nil, nil)
	defBytes, err := json.Marshal(defWire)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(defBytes, []byte("env_policy")) {
		t.Fatalf("default spec JSON should omit env_policy: %s", defBytes)
	}
}
