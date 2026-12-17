package app_test

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

func TestSnapshotRoundTripFreezesCompactionThreshold(t *testing.T) {
	caps := modelapp.Capabilities{
		Key:                 "gpt-test",
		Name:                "GPT Test",
		In:                  []modeldomain.Modality{modeldomain.ModalityText},
		Out:                 []modeldomain.Modality{modeldomain.ModalityText},
		SupportsTools:       true,
		ContextWindow:       1_000_000,
		CompactionThreshold: 450_000,
		Instructions:        "Verify outputs before finishing.",
	}
	facts := app.FactsOf(caps)
	if facts.CompactionThreshold != 450_000 || facts.Instructions != "Verify outputs before finishing." {
		t.Fatalf("FactsOf = (%d, %q), want (450000, Verify outputs before finishing.)", facts.CompactionThreshold, facts.Instructions)
	}
	orig := domain.RunConfig{
		Source:     domain.PresetRef{Kind: domain.RefBuiltin, ID: "builtin:chat"},
		Model:      "m1",
		ModelFacts: facts,
		Mode:       domain.ModeChat,
	}
	raw, err := app.EncodeRunConfig(orig, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := app.DecodeRunConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.ModelFacts.CompactionThreshold != 450_000 || got.ModelFacts.Instructions != "Verify outputs before finishing." {
		t.Fatalf("decoded = (%d, %q), want (450000, Verify outputs before finishing.)", got.ModelFacts.CompactionThreshold, got.ModelFacts.Instructions)
	}

	// Legacy snapshots written before compaction_threshold / instructions existed
	// decode to zero values.
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	mf := m["model_facts"].(map[string]any)
	delete(mf, "compaction_threshold")
	delete(mf, "instructions")
	legacy, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := app.DecodeRunConfig(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if gotLegacy.ModelFacts.CompactionThreshold != 0 || gotLegacy.ModelFacts.Instructions != "" {
		t.Fatalf("legacy = (%d, %q), want (0, empty)", gotLegacy.ModelFacts.CompactionThreshold, gotLegacy.ModelFacts.Instructions)
	}
}

func TestSnapshotRoundTripHiddenFlag(t *testing.T) {
	orig := domain.RunConfig{
		Source: domain.PresetRef{Kind: domain.RefBuiltin, ID: "builtin:memory-maintenance"},
		Model:  "m1",
		Mode:   domain.ModeAgent,
		Hidden: true,
	}
	raw, err := app.EncodeRunConfig(orig, nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if hidden, ok := m["hidden"].(bool); !ok || !hidden {
		t.Fatalf("encoded snapshot missing hidden=true: %s", raw)
	}
	got, err := app.DecodeRunConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Hidden {
		t.Fatalf("decoded Hidden = false, want true")
	}

	delete(m, "hidden")
	legacy, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := app.DecodeRunConfig(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if gotLegacy.Hidden {
		t.Fatalf("legacy snapshot without hidden decoded Hidden = true, want false")
	}
}
