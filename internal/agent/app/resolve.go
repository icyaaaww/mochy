package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/tool"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

// Resolved is what admission freezes: the tool selection, and the whole
// RunConfig as opaque Snapshot bytes for run to persist.
type Resolved struct {
	Selection tool.Selection
	Snapshot  []byte
}

// ResolveRunConfig freezes the agent of a run. It runs outside the
// admission transaction.
type ResolveRunConfig struct {
	presets Presets
	tx      txRepos
	models  ModelCatalog
	groups  ToolGroups
	skills  skillReader
	o       options
}

func NewResolveRunConfig(p Presets, t Transactor, b Binder, m ModelCatalog, g ToolGroups, gs GlobalSkills, us UserSkills, opts ...Option) *ResolveRunConfig {
	return &ResolveRunConfig{presets: p, tx: txRepos{t, b}, models: m, groups: g, skills: skillReader{gs, us}, o: newOptions(opts)}
}

func (u *ResolveRunConfig) Do(ctx context.Context, owner kernel.OwnerID, choice domain.AgentChoice, ov domain.RunOverrides) (Resolved, error) {
	base, draft, err := u.source(ctx, owner, choice)
	if err != nil {
		return Resolved{}, err
	}
	ov, err = u.o.fillModel(ctx, owner, domain.Effective(base, draft, ov), ov)
	if err != nil {
		return Resolved{}, err
	}
	spec := domain.Effective(base, draft, ov)
	model, err := domain.EffectiveModel(base, draft, ov)
	if err != nil {
		return Resolved{}, err
	}
	c, err := u.models.Capabilities(ctx, owner, modeldomain.ModelID(model))
	if err != nil {
		return Resolved{}, err
	}
	caps := domain.ModelCaps{ThinkingLevels: c.Thinking.Levels, ThinkingDefault: c.Thinking.Default}
	catalog, err := u.skills.catalogOf(ctx, owner, spec.Skills)
	if err != nil {
		return Resolved{}, err
	}
	cfg, err := domain.Resolve(base, draft, ov, caps, catalog)
	if err != nil {
		return Resolved{}, err
	}
	if len(cfg.ToolGroups) > 0 {
		if err := u.groups.KnownGroups(cfg.ToolGroups); err != nil {
			return Resolved{}, err
		}
	}
	if cfg.Presets, err = u.catalog(ctx, owner, cfg); err != nil {
		return Resolved{}, err
	}
	snap, err := EncodeRunConfig(cfg)
	if err != nil {
		return Resolved{}, err
	}
	return Resolved{Selection: SelectionOf(cfg), Snapshot: snap}, nil
}

// source reads the chosen agent: a preset, a tree's draft and its base, or
// an inline Spec, standing alone or run as the preset it names. With WithAgentDefaults no choice is the
// chat built-in carrying those defaults; without it no choice stays
// ErrInvalidSpec. A draft whose base preset was deleted still resolves,
// against an empty base.
func (u *ResolveRunConfig) source(ctx context.Context, owner kernel.OwnerID, c domain.AgentChoice) (domain.PresetView, *domain.Draft, error) {
	builtins := u.o.builtins()
	set := 0
	for _, ok := range []bool{c.PresetID != "", c.UseDraft != "", c.Inline != nil} {
		if ok {
			set++
		}
	}
	named := c.Inline != nil && c.PresetID != ""
	if named {
		set--
	}
	switch {
	case set > 1:
		return domain.PresetView{}, nil, fmt.Errorf("%w: choose at most one of preset, draft or inline config", domain.ErrInvalidSpec)
	case set == 0 && u.o.defaults == nil:
		return domain.PresetView{}, nil, fmt.Errorf("%w: choose a preset, draft or inline config", domain.ErrInvalidSpec)
	case set == 0:
		v, err := agentView(ctx, u.presets, builtins, owner, domain.BuiltinPrefix+"chat")
		return v, nil, err
	case named:
		v, err := agentView(ctx, u.presets, builtins, owner, c.PresetID)
		if err != nil {
			return domain.PresetView{}, nil, err
		}
		return domain.NamedInlineView(*c.Inline, v), nil, nil
	case c.Inline != nil:
		return domain.InlineView(*c.Inline), nil, nil
	case c.PresetID != "":
		v, err := agentView(ctx, u.presets, builtins, owner, c.PresetID)
		return v, nil, err
	}
	var d *domain.Draft
	err := u.tx.do(ctx, func(r Repos) error {
		var err error
		d, err = r.Drafts.Get(owner, c.UseDraft)
		return err
	})
	if err != nil {
		return domain.PresetView{}, nil, err
	}
	if d == nil {
		return domain.PresetView{}, nil, domain.ErrDraftNotFound
	}
	base, err := agentView(ctx, u.presets, builtins, owner, d.Base().ID)
	if errors.Is(err, domain.ErrPresetNotFound) {
		return domain.PresetView{}, d, nil
	}
	return base, d, err
}

// catalog is what a run that may delegate lists for the sub-agent tool:
// the owner's saved agents that describe themselves, in list order (old
// presetCatalog). A run that cannot delegate lists none.
func (u *ResolveRunConfig) catalog(ctx context.Context, owner kernel.OwnerID, cfg domain.RunConfig) ([]tool.Preset, error) {
	if cfg.Mode != domain.ModeAgent || !slices.Contains(toolsdomain.ExpandGroups(cfg.ToolGroups), toolsdomain.GroupDelegation) {
		return nil, nil
	}
	user, err := u.presets.List(ctx, owner)
	if err != nil {
		return nil, err
	}
	var out []tool.Preset
	for _, v := range domain.ListAgents(nil, user) {
		if d := strings.Join(strings.Fields(v.Spec.Description), " "); d != "" {
			out = append(out, tool.Preset{ID: string(v.Ref.ID), Name: v.Spec.Name, Description: d})
		}
	}
	return out, nil
}
