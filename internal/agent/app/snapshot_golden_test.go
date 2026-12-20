package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

// TestSnapshotGolden pins the stored bytes of a run config snapshot: the
// model facts with the image capabilities a run decides on, the skill
// names, and next to them the "skills" pins an older server reads, every
// field under that server's name. Legacy v1 snapshots carrying only pins
// and "presets" still decode their skill names cleanly.
func TestSnapshotGolden(t *testing.T) {
	tools := true
	textImage := []modeldomain.Modality{modeldomain.ModalityText, modeldomain.ModalityImage}
	c := domain.RunConfig{
		Source: domain.PresetRef{Kind: domain.RefDraft, ID: "p1", Version: 3}, Instructions: "i",
		Model: "m1", Thinking: kernel.ThinkingHigh, Mode: domain.ModeAgent, ToolGroups: []string{"fs"},
		SkillNames: []domain.SkillName{"pdf"},
		ModelFacts: domain.ModelFacts{Key: "m1-key", Name: "M One", In: textImage, Out: textImage, SupportsTools: &tools,
			Image: &modeldomain.ImageCapabilities{AspectRatios: []string{"1:1", "16:9"}, Resolutions: []string{"1K"},
				Qualities: []string{"high"}, Backgrounds: []string{"opaque"}, MaxN: 2, MaxInputImages: 4}},
	}
	catalog := []domain.Skill{
		{Name: "pdf", Description: "d", Source: domain.SourceUser, Hash: "abc",
			AllowedTools: "Read Bash(git:*)", NoModelInvocation: true, Body: "b"},
		{Name: "sql", Description: "unselected", Source: domain.SourceGlobal, Hash: "def"},
	}
	const want = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"model_facts":{"key":"m1-key","name":"M One","in":["text","image"],"out":["text","image"],"supports_tools":true,` +
		`"image":{"aspect_ratios":["1:1","16:9"],"resolutions":["1K"],"qualities":["high"],"backgrounds":["opaque"],` +
		`"max_n":2,"max_input_images":4}},` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],"skill_names":["pdf"],` +
		`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc",` +
		`"allowed_tools":"Read Bash(git:*)","no_model_invocation":true,"body":"b"}]}`
	b, err := EncodeRunConfig(c, catalog)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != want {
		t.Fatalf("snapshot =\n%s\nwant\n%s", b, want)
	}
	if got, err := DecodeRunConfig([]byte(want)); err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("decode golden = %+v %v, want %+v", got, err, c)
	}
	// Isolated env_policy round-trips cleanly while default stays omitted from golden wire bytes.
	iso := c
	iso.EnvPolicy = domain.EnvPolicyIsolated
	isoBytes, err := EncodeRunConfig(iso, catalog)
	if err != nil {
		t.Fatal(err)
	}
	gotIso, err := DecodeRunConfig(isoBytes)
	if err != nil || !reflect.DeepEqual(gotIso, iso) {
		t.Fatalf("decode isolated snapshot = %+v %v, want %+v", gotIso, err, iso)
	}
	// WithEnvPolicy freezes EnvPolicyIsolated while preserving legacy skill pins and all other fields.
	patched, err := WithEnvPolicy(b, domain.EnvPolicyIsolated)
	if err != nil {
		t.Fatalf("WithEnvPolicy: %v", err)
	}
	if !bytes.Equal(patched, isoBytes) {
		t.Fatalf("WithEnvPolicy =\n%s\nwant\n%s", patched, isoBytes)
	}
	same, err := WithEnvPolicy(patched, domain.EnvPolicyIsolated)
	if err != nil || !bytes.Equal(same, patched) {
		t.Fatalf("WithEnvPolicy idempotent = %s, %v", same, err)
	}
	if _, err := WithEnvPolicy(b, "bogus"); !errors.Is(err, domain.ErrInvalidSpec) {
		t.Fatalf("WithEnvPolicy invalid = %v, want ErrInvalidSpec", err)
	}

	const legacy = `{"v":1,"source":{"kind":"draft","id":"p1","version":3},"instructions":"i","model":"m1",` +
		`"thinking":"high","mode":"agent","tool_groups":["fs"],` +
		`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc"}],` +
		`"presets":[{"id":"p2","name":"Reviewer","description":"reviews"}]}`
	unfrozen := c
	unfrozen.ModelFacts = domain.ModelFacts{}
	fromLegacy, err := DecodeRunConfig([]byte(legacy))
	if err != nil || !reflect.DeepEqual(fromLegacy, unfrozen) {
		t.Fatalf("decode legacy = %+v %v, want %+v", fromLegacy, err, unfrozen)
	}
}

// The skill names are the selection; pins written beside them for an
// older server are not read back.
func TestSnapshotSkillNamesWinOverPins(t *testing.T) {
	const both = `{"v":1,"source":{"kind":"","id":"","version":0},"model":"m1","thinking":"","mode":"agent",` +
		`"skill_names":["pdf"],"skills":[{"name":"sql","description":"d","source":"global","hash":"abc"}]}`
	got, err := DecodeRunConfig([]byte(both))
	if err != nil || !reflect.DeepEqual(got.SkillNames, []domain.SkillName{"pdf"}) {
		t.Fatalf("decode = %+v %v, want skill names [pdf]", got, err)
	}
}

// olderPin is a skill pin as an older server decodes it from a snapshot;
// it refuses a pin with no hash or with a source other than global or user,
// and serves a pin's body as the skill's instructions.
type olderPin struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	Hash        string `json:"hash"`
	NoModel     bool   `json:"no_model_invocation"`
	Body        string `json:"body"`
}

// A run admitted with selected skills carries, for an older server, a pin
// of each as admission read it: user shadowing global, with its hash,
// description and body.
func TestAdmissionPinsSelectedSkillsForOlderServers(t *testing.T) {
	e := newEnv()
	resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user)
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", Skills: []domain.SkillName{"sql", "pdf"}}
	r, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	var w struct {
		Skills []olderPin `json:"skills"`
	}
	if err := json.Unmarshal(r.Snapshot, &w); err != nil {
		t.Fatal(err)
	}
	pins := map[string]olderPin{}
	for _, p := range w.Skills {
		pins[p.Name] = p
	}
	for _, c := range []struct {
		name    domain.SkillName
		src     domain.SkillSource
		content string
	}{
		{"pdf", domain.SourceUser, e.user["alice"]["pdf"]},
		{"sql", domain.SourceGlobal, e.global["sql"]},
	} {
		s, err := ParseSkill(c.src, []byte(c.content))
		if err != nil {
			t.Fatal(err)
		}
		want := olderPin{Name: string(c.name), Description: s.Description, Source: string(c.src), Hash: string(s.Hash), Body: s.Body}
		if got := pins[string(c.name)]; got != want || got.Hash == "" {
			t.Errorf("pin %s = %+v, want %+v", c.name, got, want)
		}
	}
	if len(w.Skills) != 2 {
		t.Errorf("pins = %+v, want one per selected skill", w.Skills)
	}

	none := domain.Spec{Mode: domain.ModeAgent, Model: "m1"}
	r, err = resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &none}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(r.Snapshot, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["skills"]; ok {
		t.Errorf("snapshot without skills = %s, want no pins", r.Snapshot)
	}
}

func TestSnapshotImageModelAndParamsRoundTrip(t *testing.T) {
	c := domain.RunConfig{
		Source:     domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1},
		Name:       "Painter",
		Model:      "m1",
		ImageModel: "img-m1",
		ImageParams: &domain.ImageParams{
			AspectRatio: "16:9",
			Resolution:  "2K",
			Quality:     "high",
			Background:  "transparent",
			N:           2,
		},
		Mode:       domain.ModeAgent,
		ToolGroups: []string{"image"},
	}
	b, err := EncodeRunConfig(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeRunConfig(b)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatalf("round-trip = %+v %v, want %+v", got, err, c)
	}
	if sel := SelectionOf(got); sel.ImageModel != "img-m1" || sel.Mode != "agent" {
		t.Fatalf("SelectionOf = %+v", sel)
	}
	// Snapshot version stays 1 for N-1 rollback compatibility.
	var hdr struct {
		V int `json:"v"`
	}
	if err := json.Unmarshal(b, &hdr); err != nil || hdr.V != 1 {
		t.Fatalf("snapshot version = %d, err = %v, want 1", hdr.V, err)
	}
}

// oneModel is a catalog whose every model is the entry it holds.
type oneModel modelapp.Capabilities

func (m oneModel) Capabilities(context.Context, kernel.OwnerID, modeldomain.ModelID) (modelapp.Capabilities, error) {
	return modelapp.Capabilities(m), nil
}

// Resolution freezes the facts of the model it reads into the snapshot,
// under model_facts: its image capabilities with them, all but the hints
// that shape a provider's request, which the model context reads at each
// call.
func TestResolveFreezesModelFacts(t *testing.T) {
	e := newEnv()
	c := modelapp.Capabilities{Key: "img-1", Name: "Image One",
		In:  []modeldomain.Modality{modeldomain.ModalityText, modeldomain.ModalityImage},
		Out: []modeldomain.Modality{modeldomain.ModalityImage}, ContextWindow: 1000,
		Image: &modeldomain.ImageCapabilities{AspectRatios: []string{"1:1"}, Qualities: []string{"low", "high"}, MaxN: 2,
			MaxInputImages: 3, MaxInputImageBytes: 10 << 20, OmitOutputFormat: true, SizeSpec: &modeldomain.ImageSizeSpec{Step: 16}}}
	resolver := NewResolveRunConfig(fakePresets{e.w}, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, oneModel(c), e.groups, e.global, e.user)
	in := domain.Spec{Mode: domain.ModeChat, Model: "img"}
	r, err := resolver.Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := DecodeRunConfig(r.Snapshot)
	noTools := false
	want := domain.ModelFacts{Key: "img-1", Name: "Image One", In: c.In, Out: c.Out, SupportsTools: &noTools,
		Image: &modeldomain.ImageCapabilities{AspectRatios: []string{"1:1"}, Qualities: []string{"low", "high"}, MaxN: 2, MaxInputImages: 3}}
	if err != nil || !reflect.DeepEqual(cfg.ModelFacts, want) || !cfg.ModelFacts.Frozen() {
		t.Fatalf("frozen facts = %+v, %v; want %+v", cfg.ModelFacts, err, want)
	}
	var stored struct {
		Facts json.RawMessage `json:"model_facts"`
	}
	if err := json.Unmarshal(r.Snapshot, &stored); err != nil {
		t.Fatal(err)
	}
	const wantStored = `{"key":"img-1","name":"Image One","in":["text","image"],"out":["image"],"supports_tools":false,` +
		`"image":{"aspect_ratios":["1:1"],"qualities":["low","high"],"max_n":2,"max_input_images":3}}`
	if string(stored.Facts) != wantStored {
		t.Fatalf("stored model_facts = %s, want %s", stored.Facts, wantStored)
	}
}

// A snapshot an older server wrote has no model facts: they decode as not
// frozen, so what depends on its model reads the catalog, and the snapshot
// re-encodes unchanged. The zero facts decide as a model declaring nothing
// (text out, images and tools taken, no pure-image run), which is what a
// model the catalog cannot show is taken for.
func TestSnapshotWithoutModelFacts(t *testing.T) {
	const older = `{"v":1,"source":{"kind":"user","id":"p1","version":1},"model":"m1","thinking":"high","mode":"agent"}`
	cfg, err := DecodeRunConfig([]byte(older))
	if err != nil || !reflect.DeepEqual(cfg.ModelFacts, domain.ModelFacts{}) || cfg.ModelFacts.Frozen() {
		t.Fatalf("facts = %+v, %v; want none, not frozen", cfg.ModelFacts, err)
	}
	caps := cfg.ModelFacts.Capabilities()
	if !caps.OutputsText() || !caps.AcceptsImage() || !caps.ToolsSupported() || caps.IsPureImage() {
		t.Fatalf("zero facts decide as %+v", caps)
	}
	if b, err := EncodeRunConfig(cfg, nil); err != nil || string(b) != older {
		t.Fatalf("re-encoded = %s, %v; want %s", b, err, older)
	}
}

// SelectionOf states whether the run's model takes image input from its
// frozen facts, whatever the mode: the tool set decides what that means
// for each mode.
func TestSelectionOfCarriesImageInput(t *testing.T) {
	text := []modeldomain.Modality{modeldomain.ModalityText}
	textImage := []modeldomain.Modality{modeldomain.ModalityText, modeldomain.ModalityImage}
	for _, tc := range []struct {
		name string
		mode domain.Mode
		in   []modeldomain.Modality
		want bool
	}{
		{"vision agent", domain.ModeAgent, textImage, true},
		{"vision chat", domain.ModeChat, textImage, true},
		{"text agent", domain.ModeAgent, text, false},
	} {
		c := domain.RunConfig{Mode: tc.mode, ModelFacts: domain.ModelFacts{In: tc.in, Out: text}}
		if got := SelectionOf(c).MainAcceptsImages; got != tc.want {
			t.Errorf("%s: MainAcceptsImages = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestSelectionFromSnapshot(t *testing.T) {
	t.Run("recorded selection returns deep clone", func(t *testing.T) {
		tools := []string{"web"}
		skills := []string{}
		sel := &RunSelection{PresetID: "p1", Model: "m1", Tools: &tools, Skills: &skills}
		b, err := EncodeRunConfigWithSelection(domain.RunConfig{
			Source: domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1},
			Model:  "m1", Mode: domain.ModeAgent, ToolGroups: []string{"web"},
		}, nil, sel)
		if err != nil {
			t.Fatal(err)
		}
		got, err := SelectionFromSnapshot(b)
		if err != nil || got == nil || got.PresetID != "p1" || got.Model != "m1" ||
			got.Tools == nil || !reflect.DeepEqual(*got.Tools, []string{"web"}) ||
			got.Skills == nil || len(*got.Skills) != 0 {
			t.Fatalf("SelectionFromSnapshot = %+v, %v", got, err)
		}
		(*got.Tools)[0] = "mutated"
		got2, err := SelectionFromSnapshot(b)
		if err != nil || (*got2.Tools)[0] != "web" {
			t.Fatalf("SelectionFromSnapshot clone broken: %+v, %v", got2, err)
		}
	})

	t.Run("legacy user preset reconstructs empty skills and image model", func(t *testing.T) {
		b, err := EncodeRunConfig(domain.RunConfig{
			Source:     domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 2},
			Model:      "m1",
			ImageModel: "img-m1",
			Thinking:   kernel.ThinkingHigh,
			Mode:       domain.ModeAgent,
			ToolGroups: []string{"fs"},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := SelectionFromSnapshot(b)
		if err != nil || got == nil {
			t.Fatalf("SelectionFromSnapshot = %+v, %v", got, err)
		}
		if got.PresetID != "p1" || got.Model != "m1" || got.ImageModel == nil || *got.ImageModel != "img-m1" ||
			got.Thinking == nil || *got.Thinking != kernel.ThinkingHigh ||
			got.Tools == nil || !reflect.DeepEqual(*got.Tools, []string{"fs"}) ||
			got.Skills == nil || len(*got.Skills) != 0 {
			t.Fatalf("reconstructed user preset = %+v", got)
		}
	})

	t.Run("legacy builtin agent reconstructs preset_id", func(t *testing.T) {
		b, err := EncodeRunConfig(domain.RunConfig{
			Source:     domain.PresetRef{Kind: domain.RefBuiltin, ID: domain.BuiltinPrefix + "agent", Version: 1},
			Model:      "m1",
			Mode:       domain.ModeAgent,
			ToolGroups: []string{"web"},
		}, nil)
		if err != nil {
			t.Fatal(err)
		}
		got, err := SelectionFromSnapshot(b)
		if err != nil || got == nil || got.PresetID != domain.BuiltinPrefix+"agent" || got.Inline != nil {
			t.Fatalf("reconstructed builtin agent = %+v, %v", got, err)
		}
	})

	t.Run("legacy inline reconstructs skills from legacy pins", func(t *testing.T) {
		const legacy = `{"v":1,"source":{"kind":"inline","id":"","version":0},"instructions":"be brief","model":"m1",` +
			`"thinking":"","mode":"agent","tool_groups":["fs"],` +
			`"skills":[{"name":"pdf","description":"d","source":"user","hash":"abc"}]}`
		got, err := SelectionFromSnapshot([]byte(legacy))
		if err != nil || got == nil || got.Inline == nil {
			t.Fatalf("reconstructed inline = %+v, %v", got, err)
		}
		if got.Inline.Instructions != "be brief" || !reflect.DeepEqual(got.Inline.Tools, []string{"fs"}) ||
			!reflect.DeepEqual(got.Inline.Skills, []string{"pdf"}) {
			t.Fatalf("reconstructed inline fields = %+v", got.Inline)
		}
	})

	t.Run("legacy chat with and without instructions", func(t *testing.T) {
		bare, err := EncodeRunConfig(domain.RunConfig{Model: "m1", Mode: domain.ModeChat}, nil)
		if err != nil {
			t.Fatal(err)
		}
		gotBare, err := SelectionFromSnapshot(bare)
		if err != nil || gotBare == nil || gotBare.PresetID != domain.BuiltinPrefix+"chat" || gotBare.SystemPrompt != "" {
			t.Fatalf("legacy bare chat = %+v, %v", gotBare, err)
		}
		prompted, err := EncodeRunConfig(domain.RunConfig{Model: "m1", Mode: domain.ModeChat, Instructions: "reply briefly"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		gotPrompted, err := SelectionFromSnapshot(prompted)
		if err != nil || gotPrompted == nil || gotPrompted.PresetID != "" || gotPrompted.SystemPrompt != "reply briefly" {
			t.Fatalf("legacy prompted chat = %+v, %v", gotPrompted, err)
		}
	})

	t.Run("hidden and unmodeled snapshots return nil", func(t *testing.T) {
		hidden, err := EncodeRunConfigWithSelection(domain.RunConfig{
			Model: "m1", Mode: domain.ModeAgent, Hidden: true,
		}, nil, &RunSelection{PresetID: "p1", Model: "m1"})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := SelectionFromSnapshot(hidden); err != nil || got != nil {
			t.Fatalf("hidden snapshot = %+v, %v; want nil", got, err)
		}
		unmodeled, err := EncodeRunConfig(domain.RunConfig{Instructions: "cfg", Mode: domain.ModeAgent}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := SelectionFromSnapshot(unmodeled); err != nil || got != nil {
			t.Fatalf("unmodeled snapshot = %+v, %v; want nil", got, err)
		}
	})
}
