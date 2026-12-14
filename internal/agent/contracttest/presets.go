package contracttest

import (
	"context"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/agent/domain"
)

// presetCreateGet: every Spec field survives the round trip, chat and agent.
func presetCreateGet(t *testing.T, p Ports) {
	ctx := context.Background()
	owner := ownerOf(t, "o")
	for _, s := range []domain.Spec{agentSpec("Full"), chatSpec("Bare")} {
		id := domain.PresetID("p-" + s.Name)
		created := create(t, p, newPreset(t, owner, id, s))
		got, err := p.Presets.Get(ctx, owner, id)
		must(t, "Get", err)
		if !reflect.DeepEqual(got.Snapshot(), created.Snapshot()) || got.Version() != 1 {
			t.Fatalf("Get = %+v, want %+v at version 1", got.Snapshot(), created.Snapshot())
		}
	}
	_, err := p.Presets.Get(ctx, owner, "absent")
	wantErr(t, "Get absent", err, domain.ErrPresetNotFound)
	_, err = p.Presets.Get(ctx, ownerOf(t, "other"), "p-Full")
	wantErr(t, "Get under another owner", err, domain.ErrPresetNotFound)
}

// presetCreateRetry: the same id and Spec returns the stored row; another
// Spec under that id is ErrConflict.
func presetCreateRetry(t *testing.T, p Ports) {
	owner := ownerOf(t, "o")
	first := create(t, p, newPreset(t, owner, "p1", agentSpec("A")))
	again := create(t, p, newPreset(t, owner, "p1", agentSpec("A")))
	if !reflect.DeepEqual(again.Snapshot(), first.Snapshot()) {
		t.Fatalf("retry = %+v, want %+v", again.Snapshot(), first.Snapshot())
	}
	changed := agentSpec("A")
	changed.Instructions = "different"
	_, err := p.Presets.Create(context.Background(), newPreset(t, owner, "p1", changed))
	wantErr(t, "same id, other Spec", err, domain.ErrConflict)
}

// presetNameUnique: a name is unique per owner only.
func presetNameUnique(t *testing.T, p Ports) {
	ctx := context.Background()
	owner := ownerOf(t, "o")
	create(t, p, newPreset(t, owner, "p1", agentSpec("Same")))
	_, err := p.Presets.Create(ctx, newPreset(t, owner, "p2", agentSpec("Same")))
	wantErr(t, "second id, same name", err, domain.ErrNameTaken)
	create(t, p, newPreset(t, ownerOf(t, "other"), "p2", agentSpec("Same")))
	if _, err := p.Presets.Get(ctx, owner, "p2"); err == nil {
		t.Fatal("refused preset was stored")
	}
}

// presetListPerOwner: List returns the owner's presets only, none for an
// owner without any.
func presetListPerOwner(t *testing.T, p Ports) {
	ctx := context.Background()
	owner, other := ownerOf(t, "o"), ownerOf(t, "x")
	create(t, p, newPreset(t, owner, "b", agentSpec("Beta")))
	create(t, p, newPreset(t, owner, "a", chatSpec("Alpha")))
	create(t, p, newPreset(t, other, "c", chatSpec("Gamma")))
	got, err := p.Presets.List(ctx, owner)
	must(t, "List", err)
	ids := map[domain.PresetID]bool{}
	for _, pr := range got {
		ids[pr.ID()] = true
	}
	if len(got) != 2 || !ids["a"] || !ids["b"] {
		t.Fatalf("List = %v, want a and b", ids)
	}
	none, err := p.Presets.List(ctx, ownerOf(t, "empty"))
	must(t, "List empty", err)
	if len(none) != 0 {
		t.Fatalf("List of an owner without presets = %d rows", len(none))
	}
}

// presetSave: a version CAS; a stale version is ErrConflict, a missing row
// ErrPresetNotFound, a clashing name ErrNameTaken with nothing written. The
// Spec replaces the stored one (domain.Preset.Replace), memory sections it
// leaves unset keeping the stored row's and an empty list clearing them.
func presetSave(t *testing.T, p Ports) {
	ctx := context.Background()
	owner := ownerOf(t, "o")
	v1 := create(t, p, newPreset(t, owner, "p1", agentSpec("One")))
	create(t, p, newPreset(t, owner, "p2", agentSpec("Two")))
	v2, _, err := v1.Replace(chatSpec("Renamed"))
	must(t, "Replace", err)
	saved, err := p.Presets.Save(ctx, owner, "p1", 1, chatSpec("Renamed"))
	must(t, "Save", err)
	if !reflect.DeepEqual(saved.Snapshot(), v2.Snapshot()) {
		t.Fatalf("Save returned %+v, want %+v", saved.Snapshot(), v2.Snapshot())
	}
	got, err := p.Presets.Get(ctx, owner, "p1")
	must(t, "Get", err)
	if !reflect.DeepEqual(got.Snapshot(), v2.Snapshot()) {
		t.Fatalf("after Save = %+v, want %+v", got.Snapshot(), v2.Snapshot())
	}
	_, err = p.Presets.Save(ctx, owner, "p1", 1, chatSpec("Renamed"))
	wantErr(t, "stale Save", err, domain.ErrConflict)
	_, err = p.Presets.Save(ctx, owner, "p1", 2, agentSpec("Two"))
	wantErr(t, "Save to a taken name", err, domain.ErrNameTaken)
	got, err = p.Presets.Get(ctx, owner, "p1")
	must(t, "Get", err)
	if got.Version() != 2 || got.Spec().Name != "Renamed" {
		t.Fatalf("refused Save changed the row: %+v", got.Snapshot())
	}
	// The freed old name is usable again.
	create(t, p, newPreset(t, owner, "p3", agentSpec("One")))
	_, err = p.Presets.Save(ctx, owner, "ghost", 1, chatSpec("Ghost"))
	wantErr(t, "Save of a missing row", err, domain.ErrPresetNotFound)

	withSections := agentSpec("Four")
	withSections.MemorySections = []string{"notes"}
	create(t, p, newPreset(t, owner, "p4", withSections))
	kept, err := p.Presets.Save(ctx, owner, "p4", 1, agentSpec("Four"))
	must(t, "Save leaving memory sections unset", err)
	if got := kept.Spec().MemorySections; !reflect.DeepEqual(got, []string{"notes"}) {
		t.Fatalf("Save leaving memory sections unset stored %v, want the stored row's [notes]", got)
	}
	cleared := agentSpec("Four")
	cleared.MemorySections = []string{}
	emptied, err := p.Presets.Save(ctx, owner, "p4", 2, cleared)
	must(t, "Save clearing memory sections", err)
	got, err = p.Presets.Get(ctx, owner, "p4")
	must(t, "Get", err)
	if len(emptied.Spec().MemorySections) != 0 || len(got.Spec().MemorySections) != 0 {
		t.Fatalf("Save of [] kept memory sections: returned %v, stored %v", emptied.Spec().MemorySections, got.Spec().MemorySections)
	}
}

// presetDelete: a version CAS on a hard delete.
func presetDelete(t *testing.T, p Ports) {
	ctx := context.Background()
	owner := ownerOf(t, "o")
	create(t, p, newPreset(t, owner, "p1", agentSpec("One")))
	wantErr(t, "stale Delete", p.Presets.Delete(ctx, owner, "p1", 2), domain.ErrConflict)
	must(t, "Delete", p.Presets.Delete(ctx, owner, "p1", 1))
	_, err := p.Presets.Get(ctx, owner, "p1")
	wantErr(t, "Get deleted", err, domain.ErrPresetNotFound)
	wantErr(t, "Delete again", p.Presets.Delete(ctx, owner, "p1", 1), domain.ErrPresetNotFound)
	// No tombstone: the id and name are free again.
	create(t, p, newPreset(t, owner, "p1", agentSpec("One")))
}

// presetHint: Create, Save and Delete each publish a Hint after commit.
func presetHint(t *testing.T, p Ports) {
	ctx := context.Background()
	owner := ownerOf(t, "o")
	ch := subscribe(t, p)
	create(t, p, newPreset(t, owner, "p1", agentSpec("One")))
	expectHint(t, p, ch, string(owner))
	_, err := p.Presets.Save(ctx, owner, "p1", 1, agentSpec("Two"))
	must(t, "Save", err)
	expectHint(t, p, ch, string(owner))
	must(t, "Delete", p.Presets.Delete(ctx, owner, "p1", 2))
	expectHint(t, p, ch, string(owner))
}
