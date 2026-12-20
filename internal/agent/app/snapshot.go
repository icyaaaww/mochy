package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/tool"
)

// ErrInvalidSnapshot reports bytes that are not an encoded RunConfig of a
// known version.
var ErrInvalidSnapshot = errors.New("agent: invalid run config snapshot")

// snapshotVersion is the schema version of the encoded RunConfig.
const snapshotVersion = 1

type snapshotWire struct {
	V            int                  `json:"v"`
	Source       refWire              `json:"source"`
	Name         string               `json:"name,omitempty"`
	Instructions string               `json:"instructions,omitempty"`
	Model        string               `json:"model"`
	ModelFacts   factsWire            `json:"model_facts,omitzero"`
	ImageModel   string               `json:"image_model,omitempty"`
	ImageParams  *domain.ImageParams  `json:"image_params,omitempty"`
	Thinking     kernel.ThinkingLevel `json:"thinking"`
	Mode         string               `json:"mode"`
	ToolGroups   []string             `json:"tool_groups,omitempty"`
	SkillNames   []string             `json:"skill_names,omitempty"`
	// MemorySections are the sections whose summaries the run loads; an
	// older snapshot has none, as a run then loaded none.
	MemorySections []string `json:"memory_sections,omitempty"`
	// Selection records the RunSelection that produced this snapshot so a
	// later wake/continue/compact can re-resolve against the live preset
	// without bumping snapshotVersion; older servers ignore this field.
	Selection *RunSelection `json:"selection,omitempty"`
	Hidden    bool          `json:"hidden,omitempty"`
	// EnvPolicy freezes the preset's environment boundary policy ("", "isolated").
	EnvPolicy      string `json:"env_policy,omitempty"`
	DefaultLockEnv bool   `json:"default_lock_env,omitempty"`
	// LegacySkills are the frozen skill pins that preceded SkillNames:
	// decoded from older snapshots, and written at admission so an older
	// server that reads only these still offers the selected skills. The
	// writing can go once no older server runs.
	LegacySkills []legacyPinWire `json:"skills,omitempty"`
}

// factsWire is domain.ModelFacts as stored; a snapshot written before the
// facts were frozen has none, which decodes to the zero facts.
type factsWire struct {
	Key                 string                 `json:"key,omitempty"`
	Name                string                 `json:"name,omitempty"`
	In                  []modeldomain.Modality `json:"in,omitempty"`
	Out                 []modeldomain.Modality `json:"out,omitempty"`
	SupportsTools       *bool                  `json:"supports_tools,omitempty"`
	Image               *imageWire             `json:"image,omitempty"`
	CompactionThreshold int                    `json:"compaction_threshold,omitempty"`
	Instructions        string                 `json:"instructions,omitempty"`
}

// imageWire is what a run decides on of its model's image capabilities, as
// stored: what admission checks image_params and image input against. The
// hints that shape a provider's request are not frozen; the model context
// reads them from the catalog at each call.
type imageWire struct {
	AspectRatios   []string `json:"aspect_ratios,omitempty"`
	Resolutions    []string `json:"resolutions,omitempty"`
	Qualities      []string `json:"qualities,omitempty"`
	Backgrounds    []string `json:"backgrounds,omitempty"`
	MaxN           int      `json:"max_n,omitempty"`
	MaxInputImages int      `json:"max_input_images,omitempty"`
}

func factsWireOf(f domain.ModelFacts) factsWire {
	w := factsWire{
		Key: f.Key, Name: f.Name, In: f.In, Out: f.Out,
		SupportsTools: f.SupportsTools, CompactionThreshold: f.CompactionThreshold,
		Instructions: f.Instructions,
	}
	if c := f.Image; c != nil {
		w.Image = &imageWire{AspectRatios: c.AspectRatios, Resolutions: c.Resolutions, Qualities: c.Qualities,
			Backgrounds: c.Backgrounds, MaxN: c.MaxN, MaxInputImages: c.MaxInputImages}
	}
	return w
}

func (w factsWire) facts() domain.ModelFacts {
	f := domain.ModelFacts{
		Key: w.Key, Name: w.Name, In: w.In, Out: w.Out,
		SupportsTools: w.SupportsTools, CompactionThreshold: w.CompactionThreshold,
		Instructions: w.Instructions,
	}
	if c := w.Image; c != nil {
		f.Image = &modeldomain.ImageCapabilities{AspectRatios: c.AspectRatios, Resolutions: c.Resolutions,
			Qualities: c.Qualities, Backgrounds: c.Backgrounds, MaxN: c.MaxN, MaxInputImages: c.MaxInputImages}
	}
	return f
}

type refWire struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Version int64  `json:"version"`
}

type legacyPinWire struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Source       string `json:"source"`
	Hash         string `json:"hash"`
	AllowedTools string `json:"allowed_tools,omitempty"`
	NoModel      bool   `json:"no_model_invocation,omitempty"`
	Body         string `json:"body,omitempty"`
}

// EncodeRunConfig is the snapshot run persists as opaque bytes. Each
// selected skill found in catalog, the skills c was resolved against, is
// also pinned, as an older server reads it.
func EncodeRunConfig(c domain.RunConfig, catalog []domain.Skill) ([]byte, error) {
	return EncodeRunConfigWithSelection(c, catalog, nil)
}

// EncodeRunConfigWithSelection encodes c like EncodeRunConfig and optionally
// records the RunSelection that produced it without bumping snapshotVersion.
func EncodeRunConfigWithSelection(c domain.RunConfig, catalog []domain.Skill, sel *RunSelection) ([]byte, error) {
	var imgParams *domain.ImageParams
	if c.ImageParams != nil && !c.ImageParams.IsZero() {
		cp := *c.ImageParams
		imgParams = &cp
	}
	w := snapshotWire{
		V:            snapshotVersion,
		Source:       refWire{Kind: string(c.Source.Kind), ID: string(c.Source.ID), Version: c.Source.Version},
		Name:         c.Name,
		Instructions: c.Instructions, Model: string(c.Model), ModelFacts: factsWireOf(c.ModelFacts),
		ImageModel: string(c.ImageModel), ImageParams: imgParams, Thinking: c.Thinking,
		Mode: string(c.Mode), ToolGroups: c.ToolGroups, MemorySections: c.MemorySections, Hidden: c.Hidden,
		EnvPolicy: c.EnvPolicy, DefaultLockEnv: c.DefaultLockEnv, Selection: sel,
	}
	for _, n := range c.SkillNames {
		w.SkillNames = append(w.SkillNames, string(n))
		if i := slices.IndexFunc(catalog, func(s domain.Skill) bool { return s.Name == n }); i >= 0 {
			s := catalog[i]
			w.LegacySkills = append(w.LegacySkills, legacyPinWire{Name: string(s.Name), Description: s.Description,
				Source: string(s.Source), Hash: string(s.Hash), AllowedTools: s.AllowedTools,
				NoModel: s.NoModelInvocation, Body: s.Body})
		}
	}
	return json.Marshal(w)
}

// upcasts rewrites a snapshot of version v into one of v+1. Runs reuse
// their last run's snapshot on continue and wake, so a bump of
// snapshotVersion adds the upcast from the version it replaces.
var upcasts = map[int]func(snapshot []byte) ([]byte, error){}

func upcastSnapshot(snapshot []byte) ([]byte, error) {
	for {
		var h struct {
			V int `json:"v"`
		}
		if err := json.Unmarshal(snapshot, &h); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
		}
		if h.V == snapshotVersion {
			return snapshot, nil
		}
		up, ok := upcasts[h.V]
		if !ok {
			return nil, fmt.Errorf("%w: version %d", ErrInvalidSnapshot, h.V)
		}
		var err error
		if snapshot, err = up(snapshot); err != nil {
			return nil, fmt.Errorf("%w: version %d: %w", ErrInvalidSnapshot, h.V, err)
		}
	}
}

// WithEnvPolicy returns snapshot with EnvPolicy frozen to policy, preserving
// all other wire fields (including legacy skill pins). When snapshot already
// carries policy, it is returned unchanged.
func WithEnvPolicy(snapshot []byte, policy string) ([]byte, error) {
	if policy != domain.EnvPolicyDefault && policy != domain.EnvPolicyIsolated {
		return nil, fmt.Errorf("%w: env_policy %q", domain.ErrInvalidSpec, policy)
	}
	upcast, err := upcastSnapshot(snapshot)
	if err != nil {
		return nil, err
	}
	var w snapshotWire
	if err := json.Unmarshal(upcast, &w); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	if w.EnvPolicy == policy {
		return snapshot, nil
	}
	w.EnvPolicy = policy
	return json.Marshal(w)
}

func decodeSnapshot(snapshot []byte) (domain.RunConfig, *RunSelection, error) {
	var err error
	if snapshot, err = upcastSnapshot(snapshot); err != nil {
		return domain.RunConfig{}, nil, err
	}
	var w snapshotWire
	if err := json.Unmarshal(snapshot, &w); err != nil {
		return domain.RunConfig{}, nil, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	var imgParams *domain.ImageParams
	if w.ImageParams != nil && !w.ImageParams.IsZero() {
		cp := *w.ImageParams
		imgParams = &cp
	}
	c := domain.RunConfig{
		Source:       domain.PresetRef{Kind: domain.RefKind(w.Source.Kind), ID: domain.PresetID(w.Source.ID), Version: w.Source.Version},
		Name:         w.Name,
		Instructions: w.Instructions, Model: domain.CatalogModelID(w.Model), ModelFacts: w.ModelFacts.facts(),
		ImageModel: domain.CatalogModelID(w.ImageModel), ImageParams: imgParams, Thinking: w.Thinking,
		Mode: domain.Mode(w.Mode), ToolGroups: w.ToolGroups, MemorySections: w.MemorySections, Hidden: w.Hidden,
		EnvPolicy: w.EnvPolicy, DefaultLockEnv: w.DefaultLockEnv,
	}
	switch {
	case len(w.SkillNames) > 0:
		c.SkillNames = make([]domain.SkillName, 0, len(w.SkillNames))
		for _, n := range w.SkillNames {
			if n != "" {
				c.SkillNames = append(c.SkillNames, domain.SkillName(n))
			}
		}
	case len(w.LegacySkills) > 0:
		c.SkillNames = make([]domain.SkillName, 0, len(w.LegacySkills))
		for _, p := range w.LegacySkills {
			if p.Name != "" {
				c.SkillNames = append(c.SkillNames, domain.SkillName(p.Name))
			}
		}
	}
	var sel *RunSelection
	if w.Selection != nil {
		cp := w.Selection.Clone()
		sel = &cp
	}
	return c, sel, nil
}

// DecodeRunConfig reads back what EncodeRunConfig writes; the skill pins
// it also writes for older servers are ignored here. A snapshot of an older
// version is upcast to snapshotVersion first, and a legacy v1 snapshot
// carrying only frozen "skills" pins takes its skill names from them.
func DecodeRunConfig(snapshot []byte) (domain.RunConfig, error) {
	c, _, err := decodeSnapshot(snapshot)
	return c, err
}

// DecodeRunSelection extracts the RunSelection recorded on a snapshot, or nil
// when the snapshot predates selection recording.
func DecodeRunSelection(snapshot []byte) (*RunSelection, error) {
	_, sel, err := decodeSnapshot(snapshot)
	return sel, err
}

// SelectionFromSnapshot extracts the user-facing RunSelection represented by a
// committed run snapshot. Hidden runs (such as internal memory maintenance)
// return nil. Snapshots with a recorded Selection return a clone of it; older
// v1 snapshots reconstruct an equivalent RunSelection from their decoded RunConfig.
func SelectionFromSnapshot(snapshot []byte) (*RunSelection, error) {
	c, sel, err := decodeSnapshot(snapshot)
	if err != nil || c.Hidden {
		return nil, err
	}
	if sel != nil {
		return sel, nil
	}
	if c.Model == "" {
		return nil, nil
	}
	out := RunSelection{Model: string(c.Model)}
	if c.Thinking != "" {
		th := c.Thinking
		out.Thinking = &th
	}
	if c.ImageParams != nil {
		cp := *c.ImageParams
		out.ImageParams = &cp
	}
	if c.Mode == domain.ModeChat {
		if strings.TrimSpace(c.Instructions) != "" {
			out.SystemPrompt = c.Instructions
		} else {
			out.PresetID = domain.BuiltinPrefix + string(domain.ModeChat)
		}
		return &out, nil
	}
	skills := make([]string, len(c.SkillNames))
	for i, n := range c.SkillNames {
		skills[i] = string(n)
	}
	tools := slices.Clone(c.ToolGroups)
	if tools == nil {
		tools = []string{}
	}
	if (c.Source.Kind == domain.RefUser || c.Source.Kind == domain.RefBuiltin) && c.Source.ID != "" {
		out.PresetID = string(c.Source.ID)
		out.Tools = &tools
		out.Skills = &skills
		if c.ImageModel != "" {
			im := string(c.ImageModel)
			out.ImageModel = &im
		}
		return &out, nil
	}
	out.Inline = &InlineAgent{
		Instructions: c.Instructions,
		ImageModel:   string(c.ImageModel),
		Tools:        tools,
		Skills:       skills,
	}
	return &out, nil
}

// SelectionOf maps the tool-facing part of a RunConfig into tool.Selection,
// with whether its model's frozen facts take image input.
// Selected skill names are sorted so equivalent selections compare equal.
func SelectionOf(c domain.RunConfig) tool.Selection {
	sel := tool.Selection{
		Mode:              string(c.Mode),
		Groups:            slices.Clone(c.ToolGroups),
		MainAcceptsImages: c.ModelFacts.Capabilities().AcceptsImage(),
		ImageModel:        string(c.ImageModel),
	}
	if len(c.SkillNames) == 0 {
		return sel
	}
	sel.Skills = make([]string, len(c.SkillNames))
	for i, n := range c.SkillNames {
		sel.Skills[i] = string(n)
	}
	slices.Sort(sel.Skills)
	return sel
}
