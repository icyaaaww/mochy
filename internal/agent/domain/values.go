// Package domain holds the agent rules: presets, per-tree drafts, built-in
// agents, the skill catalog view and the resolution of a frozen RunConfig.
package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
)

// Mode is chat (no tools, skills or environment) or agent (all three).
type Mode string

const (
	ModeChat  Mode = "chat"
	ModeAgent Mode = "agent"
)

// PresetID names a preset inside its owner. Built-in IDs carry BuiltinPrefix.
type PresetID string

// BuiltinPrefix is reserved for built-in agent IDs.
const BuiltinPrefix = "builtin:"

// SkillName is the name a skill's front matter declares; SkillWarnings
// reports one breaking the naming rule.
type SkillName string

// SkillSource says where a skill's content lives.
type SkillSource string

const (
	SourceGlobal SkillSource = "global"
	SourceUser   SkillSource = "user"
)

// ContentHash is the hex SHA-256 of a skill's content.
type ContentHash string

// CatalogModelID is opaque here and interpreted by the model context. Empty
// means not specified.
type CatalogModelID string

// Spec is the full editable content of an agent.
type Spec struct {
	Name         string
	Description  string
	Instructions string
	Model        CatalogModelID
	Thinking     kernel.ThinkingLevel
	Mode         Mode
	ToolGroups   []string
	Skills       []SkillName
}

func (s Spec) clone() Spec {
	s.ToolGroups = append([]string(nil), s.ToolGroups...)
	s.Skills = append([]SkillName(nil), s.Skills...)
	return s
}

// RefKind is the kind of agent a PresetRef points at.
type RefKind string

const (
	RefBuiltin RefKind = "builtin"
	RefUser    RefKind = "user"
	RefDraft   RefKind = "draft"
	// RefInline is a request's own agent config; it has no ID or version.
	RefInline RefKind = "inline"
)

// PresetRef identifies where a Spec came from. For a draft, ID is the base
// preset and Version is the draft's own version.
type PresetRef struct {
	Kind    RefKind
	ID      PresetID
	Version int64
}

// PresetView is one entry of the agent list. CreatedAt and UpdatedAt are
// when a user preset's row was first and last written; zero for a
// built-in, an inline config and a row written before they were kept.
type PresetView struct {
	Ref                  PresetRef
	Spec                 Spec
	ReadOnly             bool
	CreatedAt, UpdatedAt time.Time
}

// RunOverrides are the composer's per-request choices; never persisted.
// Chat runs the chosen agent as a chat: its instructions, model and
// thinking, without its tools, skills or identity (old resolveRunConfig in
// chat mode).
type RunOverrides struct {
	Model    *CatalogModelID
	Thinking *kernel.ThinkingLevel
	Chat     bool
}

// AgentChoice selects the agent of a run: a preset, the draft of a tree, or
// an inline Spec that is the run's whole config. At most one field is set,
// except that an inline Spec may name the preset it runs as
// (NamedInlineView); none selects the chat built-in, which carries the
// deployment defaults.
type AgentChoice struct {
	PresetID PresetID
	UseDraft kernel.TreeID
	Inline   *Spec
}

// ModelCaps is what resolution needs from a model. ThinkingDefault is the
// level used when no spec sets one.
type ModelCaps struct {
	ThinkingLevels  []kernel.ThinkingLevel
	ThinkingDefault kernel.ThinkingLevel
}

// Skill is one parsed, visible skill. AllowedTools is the manifest's
// allowed-tools as written (ParseAllowedTools), a string so Skill stays
// comparable; empty declares nothing. NoModelInvocation is the metadata
// disable-model-invocation: true, which keeps the skill out of the catalog
// and the activate_skill description (old SkillRegistry.Catalog).
type Skill struct {
	Name              SkillName
	Description       string
	Source            SkillSource
	Hash              ContentHash
	AllowedTools      string
	NoModelInvocation bool
	// Body is the instructions after the front matter: what activating
	// the skill gives the model.
	Body string
}

// SkillPin is a skill frozen into a RunConfig. Prompt assembly reads only
// its Description; activation serves its Body, so a run keeps the skill it
// started with (old injectSkills).
type SkillPin Skill

// RunConfig is the snapshot frozen at admission; execution reads only this.
// Name is the display name of the chosen preset or draft when Source names
// one, empty for an inline config and for snapshots written before it existed.
type RunConfig struct {
	Source       PresetRef
	Name         string
	Instructions string
	Model        CatalogModelID
	Thinking     kernel.ThinkingLevel
	Mode         Mode
	ToolGroups   []string
	Skills       []SkillPin
	// Presets is the owner's described agents, frozen for a run that may
	// delegate: the sub-agent tool lists them.
	Presets []tool.Preset
}
