package app

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// CreatePreset creates a user preset under a client-generated id; a retry
// with the same id and Spec returns the stored preset.
type CreatePreset struct {
	presets Presets
	checker specChecker
}

func NewCreatePreset(p Presets, _ ModelCatalog, g ToolGroups, gs GlobalSkills, us UserSkills) *CreatePreset {
	return &CreatePreset{presets: p, checker: newChecker(g, gs, us)}
}

func (u *CreatePreset) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec) (domain.PresetView, error) {
	pr, _, err := domain.NewPreset(p.Owner, id, s)
	if err != nil {
		return domain.PresetView{}, err
	}
	if err := u.checker.check(ctx, p.Owner, s); err != nil {
		return domain.PresetView{}, err
	}
	stored, err := u.presets.Create(ctx, pr)
	if err != nil {
		return domain.PresetView{}, err
	}
	return stored.View(), nil
}

// UpdatePreset replaces a user preset's Spec under a version CAS. A Spec
// leaving the memory sections unset keeps the preset's
// (domain.KeepMemorySections).
type UpdatePreset struct {
	presets Presets
	checker specChecker
}

func NewUpdatePreset(p Presets, _ ModelCatalog, g ToolGroups, gs GlobalSkills, us UserSkills) *UpdatePreset {
	return &UpdatePreset{presets: p, checker: newChecker(g, gs, us)}
}

func (u *UpdatePreset) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec, expectedVersion int64) (domain.PresetView, error) {
	if domain.IsBuiltinID(id) {
		return domain.PresetView{}, domain.ErrBuiltinReadOnly
	}
	if err := u.checker.check(ctx, p.Owner, s); err != nil {
		return domain.PresetView{}, err
	}
	cur, err := u.presets.Get(ctx, p.Owner, id)
	if err != nil {
		return domain.PresetView{}, err
	}
	if cur.Version() != expectedVersion {
		return domain.PresetView{}, domain.ErrConflict
	}
	next, _, err := cur.Update(domain.KeepMemorySections(s, cur.Spec()))
	if err != nil {
		return domain.PresetView{}, err
	}
	stored, err := u.presets.Save(ctx, next, expectedVersion)
	if err != nil {
		return domain.PresetView{}, err
	}
	return stored.View(), nil
}

// PatchPresetOverrides applies sparse override fields (and an optional name)
// onto a user preset under a version CAS, preserving all other Spec fields.
type PatchPresetOverrides struct {
	presets Presets
	checker specChecker
}

func NewPatchPresetOverrides(p Presets, g ToolGroups, gs GlobalSkills, us UserSkills) *PatchPresetOverrides {
	return &PatchPresetOverrides{presets: p, checker: newChecker(g, gs, us)}
}

func (u *PatchPresetOverrides) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, expectedVersion int64, name *string, ov domain.PresetOverrides) (domain.PresetView, error) {
	if domain.IsBuiltinID(id) {
		return domain.PresetView{}, domain.ErrBuiltinReadOnly
	}
	if name == nil && ov.IsEmpty() {
		return domain.PresetView{}, fmt.Errorf("%w: patch requires at least one field", domain.ErrInvalidSpec)
	}
	if err := u.checker.checkOverrides(ctx, p.Owner, ov); err != nil {
		return domain.PresetView{}, err
	}
	stored, err := u.presets.Patch(ctx, p.Owner, id, expectedVersion, name, ov)
	if err != nil {
		return domain.PresetView{}, err
	}
	return stored.View(), nil
}

// DeletePreset hard-deletes a user preset under a version CAS.
type DeletePreset struct{ presets Presets }

func NewDeletePreset(p Presets) *DeletePreset { return &DeletePreset{presets: p} }

func (u *DeletePreset) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, expectedVersion int64) error {
	if domain.IsBuiltinID(id) {
		return domain.ErrBuiltinReadOnly
	}
	return u.presets.Delete(ctx, p.Owner, id, expectedVersion)
}

// ReorderPresets sets the order the owner's presets are listed in. Built-ins
// always come first and are not part of the order.
type ReorderPresets struct{ order PresetOrder }

func NewReorderPresets(o PresetOrder) *ReorderPresets { return &ReorderPresets{order: o} }

func (u *ReorderPresets) Do(ctx context.Context, p kernel.Principal, order []domain.PresetID) error {
	if len(order) == 0 {
		return domain.ErrInvalidOrder
	}
	return u.order.Reorder(ctx, p.Owner, order)
}
