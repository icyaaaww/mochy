package app

import (
	"context"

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

// UpdatePreset replaces a user preset's Spec under a version CAS.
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
	next, _, err := cur.Update(s)
	if err != nil {
		return domain.PresetView{}, err
	}
	stored, err := u.presets.Save(ctx, next, expectedVersion)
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
