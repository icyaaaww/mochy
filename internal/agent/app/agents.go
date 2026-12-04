package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ListAgents lists an owner's agents, built-ins first. Run's delegation
// tool reuses it for the sub-agent list.
type ListAgents struct {
	presets Presets
	o       options
}

func NewListAgents(p Presets, opts ...Option) *ListAgents {
	return &ListAgents{presets: p, o: newOptions(opts)}
}

func (u *ListAgents) Do(ctx context.Context, p kernel.Principal) ([]domain.PresetView, error) {
	user, err := u.presets.List(ctx, p.Owner)
	if err != nil {
		return nil, err
	}
	return domain.ListAgents(u.o.builtins(), user), nil
}

// GetAgent returns one built-in or user agent.
type GetAgent struct {
	presets Presets
	o       options
}

func NewGetAgent(p Presets, opts ...Option) *GetAgent {
	return &GetAgent{presets: p, o: newOptions(opts)}
}

func (u *GetAgent) Do(ctx context.Context, p kernel.Principal, id domain.PresetID) (domain.PresetView, error) {
	return agentView(ctx, u.presets, u.o.builtins(), p.Owner, id)
}

func agentView(ctx context.Context, presets Presets, builtins []domain.PresetView, owner kernel.OwnerID, id domain.PresetID) (domain.PresetView, error) {
	if domain.IsBuiltinID(id) {
		v, ok := domain.FindIn(builtins, id)
		if !ok {
			return domain.PresetView{}, domain.ErrPresetNotFound
		}
		return v, nil
	}
	pr, err := presets.Get(ctx, owner, id)
	if err != nil {
		return domain.PresetView{}, err
	}
	return pr.View(), nil
}

// specChecker validates a Spec against the catalogs it names: every tool
// group must exist (else ErrInvalidSpec), and every skill must be one the
// owner sees (global or their own). The model and its thinking are judged
// when a run starts (old agent_usecase.validateToolsAndSkills): a saved
// agent may name a model deleted since, or a level its ladder lacks.
type specChecker struct {
	groups ToolGroups
	skills skillReader
}

func newChecker(g ToolGroups, gs GlobalSkills, us UserSkills) specChecker {
	return specChecker{groups: g, skills: skillReader{gs, us}}
}

func (c specChecker) check(ctx context.Context, owner kernel.OwnerID, s domain.Spec) error {
	if err := domain.ValidateSpec(s); err != nil {
		return err
	}
	if err := c.checkToolGroups(s.ToolGroups); err != nil {
		return err
	}
	return c.checkSkills(ctx, owner, s.Skills)
}

func (c specChecker) checkOverrides(ctx context.Context, owner kernel.OwnerID, ov domain.PresetOverrides) error {
	if ov.ToolGroups != nil {
		if err := c.checkToolGroups(*ov.ToolGroups); err != nil {
			return err
		}
	}
	if ov.Skills != nil {
		if err := c.checkSkills(ctx, owner, *ov.Skills); err != nil {
			return err
		}
	}
	return nil
}

func (c specChecker) checkToolGroups(groups []string) error {
	if len(groups) > 0 {
		if err := c.groups.KnownGroups(groups); err != nil {
			return fmt.Errorf("%w: %w", domain.ErrInvalidSpec, err)
		}
	}
	return nil
}

func (c specChecker) checkSkills(ctx context.Context, owner kernel.OwnerID, skills []domain.SkillName) error {
	found, err := c.skills.catalogOf(ctx, owner, skills)
	if err != nil {
		return err
	}
	for _, n := range skills {
		if !slices.ContainsFunc(found, func(k domain.Skill) bool { return k.Name == n }) {
			return fmt.Errorf("%w: %q", domain.ErrUnknownSkill, n)
		}
	}
	return nil
}
