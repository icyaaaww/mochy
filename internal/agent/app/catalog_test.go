package app

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

type countingPresets struct {
	fakePresets
	lists   int
	listAts int
}

func (p *countingPresets) List(c context.Context, o kernel.OwnerID) ([]domain.Preset, error) {
	p.lists++
	return p.fakePresets.List(c, o)
}

func (p *countingPresets) ListAt(sn store.Snapshot, o kernel.OwnerID) ([]domain.Preset, error) {
	p.listAts++
	return p.fakePresets.ListAt(sn, o)
}

// ResolveRunConfig does not list or freeze saved agent presets at admission
// even when delegation is enabled; saved agents are read live at round
// boundaries via LiveCatalog.ListPresetsAt.
func TestResolveDoesNotListOrFreezePresets(t *testing.T) {
	e := newEnv()
	e.groups = fakeGroups{"fs", "delegation"}
	described := spec("explore")
	described.Description = "Read-only codebase\nsearch"
	e.create(t, "explore", described)

	cp := &countingPresets{fakePresets: fakePresets{e.w}}
	in := domain.Spec{Mode: domain.ModeAgent, Model: "m1", ToolGroups: []string{"delegation"}}
	r, err := NewResolveRunConfig(cp, fakeAtomic{e.w}, fakeAtomic{e.w}.bind, e.models, e.groups, e.global, e.user).
		Do(ctx, "alice", domain.AgentChoice{Inline: &in}, domain.RunOverrides{})
	if err != nil {
		t.Fatal(err)
	}
	if cp.lists != 0 || cp.listAts != 0 {
		t.Fatalf("ResolveRunConfig listed presets: List=%d ListAt=%d, want 0", cp.lists, cp.listAts)
	}
	if len(r.Selection.Groups) != 1 || r.Selection.Groups[0] != "delegation" {
		t.Fatalf("Selection = %+v", r.Selection)
	}
}
