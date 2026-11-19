package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// DraftSnapshot is the persisted form of a Draft. Base is the preset the
// draft started from (Kind builtin or user) and its version at that time.
type DraftSnapshot struct {
	Owner   kernel.OwnerID
	Tree    kernel.TreeID
	Base    PresetRef
	Version int64
	Spec    Spec
}

// Draft is a tree-scoped full copy of a Spec. It keeps working after its
// base preset changes or is deleted.
type Draft struct{ s DraftSnapshot }

// StartDraft creates version 1 of a tree's draft from base.
func StartDraft(owner kernel.OwnerID, tree kernel.TreeID, base PresetRef, spec Spec) (Draft, DraftChanged, error) {
	s := DraftSnapshot{Owner: owner, Tree: tree, Base: base, Version: 1, Spec: spec}
	d, err := RestoreDraft(s)
	if err != nil {
		return Draft{}, DraftChanged{}, err
	}
	return d, d.changed(), nil
}

// RestoreDraft rebuilds a Draft from its persisted snapshot.
func RestoreDraft(s DraftSnapshot) (Draft, error) {
	if s.Owner == "" || s.Tree == "" || s.Version < 1 {
		return Draft{}, fmt.Errorf("%w: draft missing owner, tree or version", ErrInvalidSpec)
	}
	if s.Base.Kind != RefBuiltin && s.Base.Kind != RefUser {
		return Draft{}, fmt.Errorf("%w: draft base kind %q", ErrInvalidSpec, s.Base.Kind)
	}
	if err := ValidateSpec(s.Spec); err != nil {
		return Draft{}, err
	}
	s.Spec = s.Spec.clone()
	return Draft{s}, nil
}

func (d Draft) Owner() kernel.OwnerID { return d.s.Owner }
func (d Draft) Tree() kernel.TreeID   { return d.s.Tree }
func (d Draft) Base() PresetRef       { return d.s.Base }
func (d Draft) Version() int64        { return d.s.Version }
func (d Draft) Spec() Spec            { return d.s.Spec.clone() }

// Snapshot returns the persisted form.
func (d Draft) Snapshot() DraftSnapshot {
	s := d.s
	s.Spec = s.Spec.clone()
	return s
}

// Edit replaces the whole Spec and bumps the version.
func (d Draft) Edit(spec Spec) (Draft, DraftChanged, error) {
	if err := ValidateSpec(spec); err != nil {
		return Draft{}, DraftChanged{}, err
	}
	s := d.s
	s.Spec = spec.clone()
	s.Version++
	return Draft{s}, d.changed(), nil
}

// Discard ends the draft.
func (d Draft) Discard() DraftChanged { return d.changed() }

func (d Draft) changed() DraftChanged { return DraftChanged{Owner: d.s.Owner, Tree: d.s.Tree} }

// PromoteDraft writes the draft back into its user base preset. base is nil
// when the base preset no longer exists.
func PromoteDraft(d Draft, base *Preset) (Preset, error) {
	if d.s.Base.Kind != RefUser || base == nil {
		return Preset{}, ErrSaveAsRequired
	}
	if base.ID() != d.s.Base.ID || base.Owner() != d.s.Owner {
		return Preset{}, fmt.Errorf("%w: base %q is not the draft's base", ErrConflict, base.ID())
	}
	if base.Version() != d.s.Base.Version {
		return Preset{}, ErrBaseChanged
	}
	p, _, err := base.Update(d.s.Spec)
	return p, err
}
