package domain

import (
	"fmt"
	"slices"
)

// Effective is the Spec a run uses. The draft, when present, replaces the
// preset's Spec; Model and Thinking then take the first non-empty value of
// override, draft, preset. A Chat override makes it a chat Spec.
func Effective(base PresetView, draft *Draft, ov RunOverrides) Spec {
	s := base.Spec.clone()
	if draft != nil {
		s = draft.Spec()
		s.Model = firstNonEmpty(s.Model, base.Spec.Model)
		s.Thinking = firstNonEmpty(s.Thinking, base.Spec.Thinking)
	}
	if ov.Model != nil {
		s.Model = firstNonEmpty(*ov.Model, s.Model)
	}
	if ov.Thinking != nil {
		s.Thinking = firstNonEmpty(*ov.Thinking, s.Thinking)
	}
	if ov.Chat {
		s.Mode, s.ToolGroups, s.Skills = ModeChat, []string{}, []SkillName{}
	}
	return s
}

func firstNonEmpty[T ~string](xs ...T) T {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}

// EffectiveModel is the model of the effective Spec; there is no owner
// default to fall back to.
func EffectiveModel(base PresetView, draft *Draft, ov RunOverrides) (CatalogModelID, error) {
	m := Effective(base, draft, ov).Model
	if m == "" {
		return "", ErrModelRequired
	}
	return m, nil
}

// Source is the ref a RunConfig records: the draft (base ID, draft version)
// or the preset itself; under a Chat override none, as an inline config.
func Source(base PresetView, draft *Draft, ov RunOverrides) PresetRef {
	switch {
	case ov.Chat:
		return PresetRef{Kind: RefInline}
	case draft != nil:
		return PresetRef{Kind: RefDraft, ID: draft.Base().ID, Version: draft.Version()}
	}
	return base.Ref
}

// Resolve freezes the effective Spec into a RunConfig. Thinking takes the
// first set value of override, draft, preset, model default, and stays
// unset when none is set, so the model thinks as its vendor's default does.
// The frozen level is the choice, not the wire level: model routing moves
// it onto the model's ladder as it is at each call (main #13) and refuses
// only a level with nothing near there.
func Resolve(base PresetView, draft *Draft, ov RunOverrides, caps ModelCaps, catalog []Skill) (RunConfig, error) {
	s := Effective(base, draft, ov)
	if err := ValidateSpec(s); err != nil {
		return RunConfig{}, err
	}
	if s.Model == "" {
		return RunConfig{}, ErrModelRequired
	}
	s.Thinking = firstNonEmpty(s.Thinking, caps.ThinkingDefault)
	pins := make([]SkillPin, 0, len(s.Skills))
	for _, name := range s.Skills {
		i := slices.IndexFunc(catalog, func(k Skill) bool { return k.Name == name })
		if i < 0 {
			return RunConfig{}, fmt.Errorf("%w: %q", ErrUnknownSkill, name)
		}
		pins = append(pins, SkillPin(catalog[i]))
	}
	src := Source(base, draft, ov)
	var name string
	if src.ID != "" {
		name = s.Name
	}
	return RunConfig{
		Source: src, Name: name, Instructions: s.Instructions, Model: s.Model,
		Thinking: s.Thinking, Mode: s.Mode, ToolGroups: s.ToolGroups, Skills: pins,
	}, nil
}

// CheckActivation allows a skill only if it was pinned at admission and its
// current content still has the pinned hash.
func CheckActivation(cfg RunConfig, name SkillName, current Skill) (SkillPin, error) {
	i := slices.IndexFunc(cfg.Skills, func(p SkillPin) bool { return p.Name == name })
	if i < 0 {
		return SkillPin{}, fmt.Errorf("%w: %q is not pinned", ErrUnknownSkill, name)
	}
	pin := cfg.Skills[i]
	if current.Name != name || current.Hash != pin.Hash {
		return SkillPin{}, fmt.Errorf("%w: %q", ErrSkillChanged, name)
	}
	return pin, nil
}
