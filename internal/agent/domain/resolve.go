package domain

import (
	"fmt"
	"slices"
)

// Effective is the Spec a run uses. The draft, when present, replaces the
// preset's Spec; Model, ImageModel and Thinking then take the first non-empty
// value of draft, preset. Run overrides then apply: non-empty Model/Thinking
// win (empty pointers inherit), while non-nil ImageModel, ToolGroups and Skills
// replace directly (so an empty value or empty slice explicitly clears them).
// A Chat override makes it a chat Spec, which loads no memory either.
func Effective(base PresetView, draft *Draft, ov RunOverrides) Spec {
	s := base.Spec.clone()
	if draft != nil {
		s = draft.Spec()
		s.Model = firstNonEmpty(s.Model, base.Spec.Model)
		s.ImageModel = firstNonEmpty(s.ImageModel, base.Spec.ImageModel)
		s.Thinking = firstNonEmpty(s.Thinking, base.Spec.Thinking)
	}
	po := ov.PresetOverrides
	if po.Model != nil && *po.Model == "" {
		po.Model = nil
	}
	if po.Thinking != nil && *po.Thinking == "" {
		po.Thinking = nil
	}
	po.applyTo(&s)
	if ov.Chat {
		s.Mode, s.ToolGroups, s.Skills, s.ImageModel = ModeChat, []string{}, []SkillName{}, ""
		s.MemorySections = nil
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

// Resolve freezes the effective Spec, and the facts of its model, into a
// RunConfig. Thinking takes the first set value of override, draft, preset,
// model default, and stays unset when none is set, so the model thinks as
// its vendor's default does.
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
	var names []SkillName
	if len(s.Skills) > 0 {
		names = make([]SkillName, 0, len(s.Skills))
		for _, name := range s.Skills {
			if !slices.ContainsFunc(catalog, func(k Skill) bool { return k.Name == name }) {
				return RunConfig{}, fmt.Errorf("%w: %q", ErrUnknownSkill, name)
			}
			names = append(names, name)
		}
	}
	src := Source(base, draft, ov)
	var name string
	if src.ID != "" {
		name = s.Name
	}
	var imgParams *ImageParams
	if ov.ImageParams != nil && !ov.ImageParams.IsZero() {
		cp := *ov.ImageParams
		imgParams = &cp
	}
	return RunConfig{
		Source: src, Name: name, Instructions: s.Instructions, Model: s.Model, ModelFacts: caps.Facts,
		ImageModel: s.ImageModel, ImageParams: imgParams,
		Thinking: s.Thinking, Mode: s.Mode, ToolGroups: s.ToolGroups, SkillNames: names,
		MemorySections: s.MemorySections, EnvPolicy: s.EnvPolicy, DefaultLockEnv: s.EffectiveDefaultLockEnv(),
	}, nil
}
