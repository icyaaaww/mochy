package domain

import (
	"fmt"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// PresetsChanged tells the owner's other devices to refresh the agent list.
type PresetsChanged struct{ Owner kernel.OwnerID }

// DraftChanged tells the owner's other devices to refresh a tree's draft.
type DraftChanged struct {
	Owner kernel.OwnerID
	Tree  kernel.TreeID
}

// PresetSnapshot is the persisted, versioned form of a Preset.
type PresetSnapshot struct {
	Owner   kernel.OwnerID
	ID      PresetID
	Version int64
	Spec    Spec
}

// Preset is a user-defined agent. Name uniqueness per owner is kept by the
// data layer's unique index, not here. pos is its place in the owner's list
// and created, updated when its row was first and last written: not
// versioned content, so not in the snapshot; the data layer sets them with
// AtPosition and Stamped.
type Preset struct {
	s                PresetSnapshot
	pos              int64
	created, updated time.Time
}

// NewPreset creates version 1 of a user preset.
func NewPreset(owner kernel.OwnerID, id PresetID, spec Spec) (Preset, PresetsChanged, error) {
	if err := ValidateUserPresetID(id); err != nil {
		return Preset{}, PresetsChanged{}, err
	}
	if err := ValidateSpec(spec); err != nil {
		return Preset{}, PresetsChanged{}, err
	}
	p := Preset{s: PresetSnapshot{Owner: owner, ID: id, Version: 1, Spec: spec.clone()}}
	return p, PresetsChanged{Owner: owner}, nil
}

// RestorePreset rebuilds a Preset from its persisted snapshot.
func RestorePreset(s PresetSnapshot) (Preset, error) {
	if s.Owner == "" || s.Version < 1 {
		return Preset{}, fmt.Errorf("%w: preset %q missing owner or version", ErrInvalidSpec, s.ID)
	}
	if err := ValidateUserPresetID(s.ID); err != nil {
		return Preset{}, err
	}
	if err := ValidateSpec(s.Spec); err != nil {
		return Preset{}, err
	}
	s.Spec = s.Spec.clone()
	return Preset{s: s}, nil
}

func (p Preset) Owner() kernel.OwnerID { return p.s.Owner }
func (p Preset) ID() PresetID          { return p.s.ID }
func (p Preset) Version() int64        { return p.s.Version }
func (p Preset) Spec() Spec            { return p.s.Spec.clone() }
func (p Preset) Position() int64       { return p.pos }

// AtPosition is p placed at pos in its owner's list; the version is kept.
func (p Preset) AtPosition(pos int64) Preset {
	p.s.Spec = p.s.Spec.clone()
	p.pos = pos
	return p
}

// Stamped is p first written at created and last at updated.
func (p Preset) Stamped(created, updated time.Time) Preset {
	p.s.Spec = p.s.Spec.clone()
	p.created, p.updated = created, updated
	return p
}

// Snapshot returns the persisted form.
func (p Preset) Snapshot() PresetSnapshot {
	s := p.s
	s.Spec = s.Spec.clone()
	return s
}

// View is the preset as the agent list shows it.
func (p Preset) View() PresetView {
	return PresetView{Ref: PresetRef{Kind: RefUser, ID: p.s.ID, Version: p.s.Version}, Spec: p.Spec(),
		CreatedAt: p.created, UpdatedAt: p.updated}
}

// Update replaces the whole Spec and bumps the version.
func (p Preset) Update(spec Spec) (Preset, PresetsChanged, error) {
	if err := ValidateSpec(spec); err != nil {
		return Preset{}, PresetsChanged{}, err
	}
	s := p.s
	s.Spec = spec.clone()
	s.Version++
	return Preset{s: s, pos: p.pos, created: p.created}, PresetsChanged{Owner: s.Owner}, nil
}

// Replace is a whole-Spec edit (PUT): spec replaces the preset's Spec,
// except that memory sections it leaves unset keep the preset's
// (KeepMemorySections). Like ApplyOverrides it reads p as stored, so the
// store applies it to the row its version CAS replaces.
func (p Preset) Replace(spec Spec) (Preset, PresetsChanged, error) {
	return p.Update(KeepMemorySections(spec, p.s.Spec))
}

// applyTo overlays every non-nil field onto s directly; nil pointers inherit
// s's existing value, while non-nil empty values or slices clear the field.
func (ov PresetOverrides) applyTo(s *Spec) {
	if ov.Model != nil {
		s.Model = *ov.Model
	}
	if ov.ImageModel != nil {
		s.ImageModel = *ov.ImageModel
	}
	if ov.Thinking != nil {
		s.Thinking = *ov.Thinking
	}
	if ov.ToolGroups != nil {
		s.ToolGroups = slices.Clone(*ov.ToolGroups)
	}
	if ov.Skills != nil {
		s.Skills = slices.Clone(*ov.Skills)
	}
}

// ApplyOverrides applies non-nil override fields (and an optional name) onto
// a copy of the preset's Spec, validates all Spec invariants and bumps the
// version. Nil pointers inherit the preset's current value; non-nil empty
// slices clear ToolGroups/Skills and non-nil empty values clear Model,
// ImageModel or Thinking.
func (p Preset) ApplyOverrides(ov PresetOverrides, name *string) (Preset, PresetsChanged, error) {
	spec := p.s.Spec.clone()
	if name != nil {
		spec.Name = *name
	}
	ov.applyTo(&spec)
	return p.Update(spec)
}

// Delete is a hard delete: frozen RunConfigs and drafts hold full copies.
func (p Preset) Delete() PresetsChanged { return PresetsChanged{Owner: p.s.Owner} }

// Builtins are derived in code, never stored. Their Model is empty so no
// catalog model ID is hard-wired; the request or a draft supplies it.
func Builtins() []PresetView { return BuiltinsWith(nil) }

// BuiltinsWith derives the built-ins in a process whose registered tool
// groups are registered: the agent built-in takes them all, as the old
// common agent took every registered group. The deployment's agent
// defaults are no part of either: they only seed a new configuration
// (DefaultSpec) and never fill a run. A nil registered gives the fixed
// built-ins.
func BuiltinsWith(registered []string) []PresetView {
	chat := Spec{Name: "Chat", Description: "Conversation without tools.", Mode: ModeChat}
	agent := Spec{
		Name:        "Agent",
		Description: "Works with tools, skills and an environment.",
		Mode:        ModeAgent,
		// Group names owned by tools and inbox; spelled here so domain imports neither.
		ToolGroups: []string{"fs", "shell", "todo", "web", "interaction"},
	}
	if registered != nil {
		agent.ToolGroups = slices.Clone(registered)
	}
	return []PresetView{builtin("chat", chat), builtin("agent", agent)}
}

func builtin(id string, s Spec) PresetView {
	return PresetView{Ref: PresetRef{Kind: RefBuiltin, ID: PresetID(BuiltinPrefix + id), Version: 1}, Spec: s, ReadOnly: true}
}

// FindBuiltin returns the built-in agent with id.
func FindBuiltin(id PresetID) (PresetView, bool) { return FindIn(Builtins(), id) }

// FindIn returns the agent with id among builtins.
func FindIn(builtins []PresetView, id PresetID) (PresetView, bool) {
	for _, b := range builtins {
		if b.Ref.ID == id {
			return b, true
		}
	}
	return PresetView{}, false
}

// ListAgents puts the built-ins first, then the user presets in list order
// (SortPresets).
func ListAgents(builtins []PresetView, user []Preset) []PresetView {
	out := slices.Clone(builtins)
	sorted := slices.Clone(user)
	SortPresets(sorted)
	for _, p := range sorted {
		out = append(out, p.View())
	}
	return out
}
