package app

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

type fixedClock struct {
	wallclock.Clock
	t time.Time
}

func (c *fixedClock) Now() time.Time { return c.t }

func TestSnapshotSelectionRoundTripAndVersionCompat(t *testing.T) {
	t.Parallel()
	cfg := domain.RunConfig{
		Source:       domain.PresetRef{Kind: domain.RefUser, ID: "p1", Version: 1},
		Mode:         domain.ModeAgent,
		Model:        "m1",
		Instructions: "sys",
		ToolGroups:   []string{"image"},
		ImageModel:   "img1",
	}

	// Legacy snapshot without selection keeps v == 1 and decodes nil selection.
	legacy, err := EncodeRunConfig(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]any
	if err := json.Unmarshal(legacy, &env); err != nil {
		t.Fatal(err)
	}
	if env["v"] != float64(1) {
		t.Fatalf("legacy snapshot v = %v, want 1", env["v"])
	}
	if _, has := env["selection"]; has {
		t.Fatalf("legacy snapshot unexpectedly contains selection key")
	}
	if gotSel, err := DecodeRunSelection(legacy); err != nil || gotSel != nil {
		t.Fatalf("DecodeRunSelection(legacy) = %+v, %v; want nil, nil", gotSel, err)
	}

	// Snapshot with selection still keeps v == 1 for rollback compatibility.
	tools := []string{"image", "web"}
	skills := []string{"s1"}
	imgModel := "img1"
	thinking := kernel.ThinkingHigh
	wantSel := &RunSelection{
		PresetID:    "p1",
		Model:       "m1",
		Thinking:    &thinking,
		Tools:       &tools,
		Skills:      &skills,
		ImageModel:  &imgModel,
		ImageParams: &modeldomain.ImageParams{AspectRatio: "3:4", Resolution: "2K"},
	}
	withSel, err := EncodeRunConfigWithSelection(cfg, nil, wantSel)
	if err != nil {
		t.Fatal(err)
	}
	env = nil
	if err := json.Unmarshal(withSel, &env); err != nil {
		t.Fatal(err)
	}
	if env["v"] != float64(1) {
		t.Fatalf("snapshot with selection v = %v, want 1", env["v"])
	}
	gotCfg, err := DecodeRunConfig(withSel)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotCfg, cfg) {
		t.Fatalf("DecodeRunConfig mismatch:\ngot  %+v\nwant %+v", gotCfg, cfg)
	}
	gotSel, err := DecodeRunSelection(withSel)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotSel, wantSel) {
		t.Fatalf("DecodeRunSelection mismatch:\ngot  %+v\nwant %+v", gotSel, wantSel)
	}
}

func TestBranchSelectionServiceValidationCASAndPurge(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	w := newWorld()
	atomic := fakeAtomic{w}
	presets := fakePresets{w}
	const owner kernel.OwnerID = "alice"
	const branch kernel.BranchID = "br1"

	p, _, err := domain.NewPreset(owner, "p1", domain.Spec{
		Name:         "Helper",
		Mode:         domain.ModeAgent,
		Model:        "m1",
		Instructions: "be concise",
		ToolGroups:   []string{"web"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := presets.Create(ctx, p); err != nil {
		t.Fatal(err)
	}

	models := fakeModels{
		"m1": {ThinkingLevels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh}},
	}
	resolve := NewResolveRunConfig(presets, atomic, atomic.bind, models, fakeGroups{"web", "image"}, fakeGlobal{"sk1": "---\nname: sk1\ndescription: d\n---\nbody"}, fakeUser{})
	clk := &fixedClock{t: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)}
	svc := NewBranchSelectionService(resolve, atomic, atomic.bind, clk)

	// Missing row returns nil.
	if got, err := svc.Get(ctx, owner, branch); err != nil || got != nil {
		t.Fatalf("Get(missing) = %+v, %v; want nil, nil", got, err)
	}

	// Rejects missing preset / unknown model / invalid inline+tools / negative version.
	if _, err := svc.Put(ctx, owner, branch, RunSelection{PresetID: "missing", Model: "m1"}, 0); !errors.Is(err, domain.ErrPresetNotFound) {
		t.Fatalf("missing preset: err = %v, want ErrPresetNotFound", err)
	}
	if _, err := svc.Put(ctx, owner, branch, RunSelection{PresetID: "p1", Model: "unknown"}, 0); !errors.Is(err, errUnknownModel) {
		t.Fatalf("unknown model: err = %v, want errUnknownModel", err)
	}
	badTools := []string{"web"}
	if _, err := svc.Put(ctx, owner, branch, RunSelection{
		Inline: &InlineAgent{Instructions: "hi"},
		Model:  "m1",
		Tools:  &badTools,
	}, 0); !errors.Is(err, domain.ErrInvalidSpec) {
		t.Fatalf("inline + tools: err = %v, want ErrInvalidSpec", err)
	}
	if _, err := svc.Put(ctx, owner, branch, RunSelection{PresetID: "p1"}, -1); !errors.Is(err, domain.ErrInvalidSpec) {
		t.Fatalf("negative expectedVersion: err = %v, want ErrInvalidSpec", err)
	}

	// Create (expectedVersion 0) succeeds and increments version to 1.
	img := "img-model"
	tools := []string{"web", "image"}
	sel1 := RunSelection{PresetID: "p1", Tools: &tools, ImageModel: &img}
	saved1, err := svc.Put(ctx, owner, branch, sel1, 0)
	if err != nil {
		t.Fatalf("Put v0: %v", err)
	}
	if saved1.Version != 1 || !saved1.UpdatedAt.Equal(clk.t) {
		t.Fatalf("saved1 = %+v", saved1)
	}

	// Duplicate create (expectedVersion 0) fails with ErrConflict.
	if _, err := svc.Put(ctx, owner, branch, sel1, 0); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate v0: err = %v, want ErrConflict", err)
	}

	// Update with version 1 succeeds; version becomes 2.
	clk.t = clk.t.Add(time.Minute)
	sel2 := RunSelection{PresetID: "p1", Chat: true}
	saved2, err := svc.Put(ctx, owner, branch, sel2, 1)
	if err != nil {
		t.Fatalf("Put v1: %v", err)
	}
	if saved2.Version != 2 || !saved2.UpdatedAt.Equal(clk.t) {
		t.Fatalf("saved2 = %+v", saved2)
	}

	// Stale expectedVersion fails with ErrConflict.
	if _, err := svc.Put(ctx, owner, branch, sel1, 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale v1: err = %v, want ErrConflict", err)
	}

	got, err := svc.Get(ctx, owner, branch)
	if err != nil || got == nil || got.Version != 2 || !got.Selection.Chat {
		t.Fatalf("Get after update = %+v, %v", got, err)
	}

	// Purge removes the branch row inside caller's transaction.
	if err := atomic.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		return PurgeBranchSelections(atomic.bind(tx), owner, []kernel.BranchID{branch})
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Get(ctx, owner, branch); err != nil || got != nil {
		t.Fatalf("Get after purge = %+v, %v; want nil, nil", got, err)
	}
}
