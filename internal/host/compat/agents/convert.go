package agents

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// agentIn is the old CreateAgentRequest and UpdateAgentRequest.
type agentIn struct {
	Name         string          `json:"name"`
	Description  string          `json:"description"`
	SystemPrompt string          `json:"system_prompt"`
	Model        string          `json:"model"`
	ImageModel   string          `json:"image_model"`
	Thinking     json.RawMessage `json:"thinking"`
	Tools        []string        `json:"tools"`
	Skills       []string        `json:"skills"`
}

// agentOut is the old AgentResponse: created_at and updated_at in RFC
// 3339, empty for a preset written before they were kept. Thinking is the
// stored level word, null for unset (old thinking.Level.MarshalJSON).
type agentOut struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
	SystemPrompt string   `json:"system_prompt"`
	Model        string   `json:"model,omitempty"`
	ImageModel   string   `json:"image_model,omitempty"`
	Thinking     *string  `json:"thinking"`
	Tools        []string `json:"tools,omitempty"`
	Skills       []string `json:"skills,omitempty"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
}

// configOut is the old default_config: a whole agent configuration.
type configOut struct {
	Model        string   `json:"model"`
	ImageModel   string   `json:"image_model,omitempty"`
	Thinking     *string  `json:"thinking"`
	SystemPrompt string   `json:"system_prompt"`
	Tools        []string `json:"tools"`
	Skills       []string `json:"skills"`
}

// thinkingIn reads the old thinking (kit.ThinkingOf); absent is unset.
func thinkingIn(raw json.RawMessage) (kernel.ThinkingLevel, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return "", nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", kit.ErrThinking
	}
	return kit.ThinkingOf(v)
}

// thinkingOut is the stored level as the old response wrote it: null for
// unset, else the word.
func thinkingOut(l kernel.ThinkingLevel) *string {
	if l == "" {
		return nil
	}
	s := string(l)
	return &s
}

// modelByKey finds the catalog entry the old frontend names by key; an
// older native preset may hold the internal id.
func modelByKey(entries []modelapp.ModelEntry, s string) (modelapp.ModelEntry, bool) {
	for _, e := range entries {
		if e.Key == s {
			return e, true
		}
	}
	for _, e := range entries {
		if string(e.ID) == s {
			return e, true
		}
	}
	return modelapp.ModelEntry{}, false
}

// spec is in as a native Spec in agent mode, as the old handler stored it:
// thinking is the chosen level whatever the model's ladder, which routing
// moves onto the ladder at each call; the model is its catalog id when the
// catalog has it, else the key as given, refused only when a run starts;
// a tool or skill named twice is kept once.
func spec(in agentIn, entries []modelapp.ModelEntry) (domain.Spec, error) {
	level, err := thinkingIn(in.Thinking)
	if err != nil {
		return domain.Spec{}, err
	}
	s := domain.Spec{Name: in.Name, Description: in.Description, Instructions: in.SystemPrompt, Mode: domain.ModeAgent,
		Thinking: level, ToolGroups: unique(in.Tools), Model: domain.CatalogModelID(in.Model),
		ImageModel: domain.CatalogModelID(in.ImageModel)}
	for _, k := range unique(in.Skills) {
		s.Skills = append(s.Skills, domain.SkillName(k))
	}
	if e, ok := modelByKey(entries, in.Model); ok && in.Model != "" {
		s.Model = domain.CatalogModelID(e.ID)
	}
	if e, ok := modelByKey(entries, in.ImageModel); ok && in.ImageModel != "" {
		s.ImageModel = domain.CatalogModelID(e.ID)
	}
	return s, nil
}

// timeOut is t as the old response wrote it (time.RFC3339); empty for the
// zero time.
func timeOut(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// unique is xs without repeats, in first-seen order; never nil.
func unique(xs []string) []string {
	out := []string{}
	for _, x := range xs {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// out is v as the old frontend reads it.
func (d *deps) out(v domain.PresetView, entries []modelapp.ModelEntry) agentOut {
	s := v.Spec
	o := agentOut{ID: string(v.Ref.ID), Name: s.Name, Description: s.Description, SystemPrompt: s.Instructions,
		Thinking: thinkingOut(s.Thinking), Tools: d.groups.names(s.ToolGroups),
		CreatedAt: timeOut(v.CreatedAt), UpdatedAt: timeOut(v.UpdatedAt)}
	if s.Model != "" {
		o.Model = string(s.Model)
		if e, ok := modelByKey(entries, string(s.Model)); ok {
			o.Model = e.Key
		}
	}
	if s.ImageModel != "" {
		o.ImageModel = string(s.ImageModel)
		if e, ok := modelByKey(entries, string(s.ImageModel)); ok {
			o.ImageModel = e.Key
		}
	}
	for _, k := range s.Skills {
		o.Skills = append(o.Skills, string(k))
	}
	return o
}
