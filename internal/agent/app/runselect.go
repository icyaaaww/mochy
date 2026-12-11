package app

import (
	"context"
	"slices"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// RunSelection is a client's agent choice for a run. Inline is a
// request-carried agent spec that is the run's whole config, run as
// PresetID when both are given (a saved agent edited on screen);
// SystemPrompt the request's system prompt. An empty Model resolves to the
// deployment default. Tools and Skills are sparse overrides allowed only with
// PresetID (without Inline or UseDraft); ImageModel distinguishes omitted
// (nil, inherit) from empty (&"", clear).
type RunSelection struct {
	PresetID     string                `json:"preset_id,omitempty"`
	UseDraft     kernel.TreeID         `json:"use_draft,omitempty"`
	Model        string                `json:"model,omitempty"`
	ImageModel   *string               `json:"image_model,omitempty"`
	ImageParams  *domain.ImageParams   `json:"image_params,omitempty"`
	Thinking     *kernel.ThinkingLevel `json:"thinking,omitempty"`
	Tools        *[]string             `json:"tools,omitempty"`
	Skills       *[]string             `json:"skills,omitempty"`
	Inline       *InlineAgent          `json:"inline,omitempty"`
	SystemPrompt string                `json:"system_prompt,omitempty"`
	// Chat runs the chosen preset or draft as a chat (domain.RunOverrides).
	Chat bool `json:"chat,omitempty"`
}

// InlineAgent is an agent spec a request carries (the old agent_config).
// Tools and Skills are as given: an empty list is no tools or skills, never
// a fallback.
type InlineAgent struct {
	Instructions string   `json:"instructions"`
	ImageModel   string   `json:"image_model,omitempty"`
	Tools        []string `json:"tools"`
	Skills       []string `json:"skills"`
}

// RunConfig is the frozen config of one run: the RunConfig bytes and its
// mode.
type RunConfig struct {
	Body []byte
	Mode domain.Mode
}

// Clone returns a deep copy of sel so persisted or shared selections do not
// alias caller slices or pointers.
func (sel RunSelection) Clone() RunSelection {
	out := sel
	if sel.ImageModel != nil {
		v := *sel.ImageModel
		out.ImageModel = &v
	}
	if sel.ImageParams != nil {
		cp := *sel.ImageParams
		out.ImageParams = &cp
	}
	if sel.Thinking != nil {
		v := *sel.Thinking
		out.Thinking = &v
	}
	if sel.Tools != nil {
		cp := slices.Clone(*sel.Tools)
		if cp == nil {
			cp = []string{}
		}
		out.Tools = &cp
	}
	if sel.Skills != nil {
		cp := slices.Clone(*sel.Skills)
		if cp == nil {
			cp = []string{}
		}
		out.Skills = &cp
	}
	if sel.Inline != nil {
		cp := *sel.Inline
		cp.Tools = slices.Clone(sel.Inline.Tools)
		if cp.Tools == nil {
			cp.Tools = []string{}
		}
		cp.Skills = slices.Clone(sel.Inline.Skills)
		if cp.Skills == nil {
			cp.Skills = []string{}
		}
		out.Inline = &cp
	}
	return out
}

// ForRun freezes the agent sel chooses for one of owner's runs.
func (u *ResolveRunConfig) ForRun(ctx context.Context, owner kernel.OwnerID, sel RunSelection) (RunConfig, error) {
	ov := domain.RunOverrides{
		ImageParams: sel.ImageParams,
		Chat:        sel.Chat,
	}
	if sel.Model != "" {
		m := domain.CatalogModelID(sel.Model)
		ov.Model = &m
	}
	if sel.Thinking != nil && *sel.Thinking != "" {
		th := *sel.Thinking
		ov.Thinking = &th
	}
	if sel.ImageModel != nil {
		im := domain.CatalogModelID(*sel.ImageModel)
		ov.ImageModel = &im
	}
	if sel.Tools != nil {
		tools := append([]string{}, *sel.Tools...)
		ov.ToolGroups = &tools
	}
	if sel.Skills != nil {
		skills := make([]domain.SkillName, len(*sel.Skills))
		for i, k := range *sel.Skills {
			skills[i] = domain.SkillName(k)
		}
		ov.Skills = &skills
	}
	res, err := u.do(ctx, owner, choiceOf(sel), ov, &sel)
	if err != nil {
		return RunConfig{}, err
	}
	cfg, err := DecodeRunConfig(res.Snapshot)
	if err != nil {
		return RunConfig{}, err
	}
	return RunConfig{Body: res.Snapshot, Mode: cfg.Mode}, nil
}

// choiceOf maps a selection to an agent choice. Inline is an agent-mode
// Spec, run as PresetID when one is given. A SystemPrompt with no preset or draft is a chat
// Spec standing alone, the old chat request; beside a preset or draft it
// is ignored, as the old system kept a saved agent's prompt.
func choiceOf(sel RunSelection) domain.AgentChoice {
	c := domain.AgentChoice{PresetID: domain.PresetID(sel.PresetID), UseDraft: sel.UseDraft}
	switch {
	case sel.Inline != nil:
		s := domain.Spec{Instructions: sel.Inline.Instructions, ImageModel: domain.CatalogModelID(sel.Inline.ImageModel),
			Mode: domain.ModeAgent, ToolGroups: append([]string{}, sel.Inline.Tools...), Skills: []domain.SkillName{}}
		for _, k := range sel.Inline.Skills {
			s.Skills = append(s.Skills, domain.SkillName(k))
		}
		c.Inline = &s
	case sel.SystemPrompt != "" && c.PresetID == "" && c.UseDraft == "":
		c.Inline = &domain.Spec{Instructions: sel.SystemPrompt, Mode: domain.ModeChat,
			ToolGroups: []string{}, Skills: []domain.SkillName{}}
	}
	return c
}
