package wire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// EpochReason values explain why a ContextEpoch was opened.
const (
	EpochReasonInitial         = "initial"
	EpochReasonCompaction      = "compaction"
	EpochReasonForkUncompacted = "fork_uncompacted"
	EpochReasonCompatVersion   = "compat_version"
	EpochReasonLegacyBaseline  = "legacy_baseline"
)

// ToolRef points to an immutable content-addressed ToolSnapshot by name and
// canonical sha256 hex digest.
type ToolRef struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// ToolSnapshot is a frozen, content-addressed tool declaration. ParamsJSON
// holds canonical sorted-key JSON Schema (empty when the tool takes no
// arguments); Hash is the hex sha256 of canonical (Name, Desc, ParamsJSON,
// CompatVersion).
type ToolSnapshot struct {
	Hash          string          `json:"hash"`
	Name          string          `json:"name"`
	Desc          string          `json:"desc"`
	ParamsJSON    json.RawMessage `json:"params_json,omitempty"`
	CompatVersion int             `json:"compat_version"`
}

// SkillSummary is the model-visible directory entry of a selected skill.
type SkillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// RecoveredSkill records the metadata of a previously invoked skill
// re-injected into a post-compaction ContextEpoch's rendered Parts.
// ContentHash holds the hex sha256 of the rendered <skill_content> block when
// untruncated (empty when Truncated is true) so duplicate activations match
// without duplicating the full skill body on the wire node.
type RecoveredSkill struct {
	Name        string `json:"name"`
	ContentHash string `json:"content_hash,omitempty"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// PresetSummary is the model-visible directory entry of a saved agent preset.
type PresetSummary struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// CloudSpaceState tracks whether the user's cloud space is available and which
// deployment space identity is mounted. LastSpaceID retains the most recent
// non-empty SpaceID across offline periods so cross-deployment switches
// (A -> offline desktop -> B) are detected when returning online.
type CloudSpaceState struct {
	Available   bool   `json:"available"`
	SpaceID     string `json:"space_id,omitempty"`
	LastSpaceID string `json:"last_space_id,omitempty"`
}

// EnvState is the structured environment snapshot folded across an Epoch and
// its Deltas so Reconciler diffs live state deterministically without parsing
// model-visible prose.
type EnvState struct {
	Skills      []SkillSummary  `json:"skills,omitempty"`
	SavedAgents []PresetSummary `json:"saved_agents,omitempty"`
	CloudSpace  CloudSpaceState `json:"cloud_space"`
	WebMonth    string          `json:"web_month,omitempty"`
}

// ContextEpoch is the immutable prefix baseline of one compaction epoch,
// stored on a RoleInjection Node. SegmentID binds the epoch to the Segment in
// effect when it opened (empty when uncompacted).
type ContextEpoch struct {
	SegmentID        string           `json:"segment_id,omitempty"`
	Tools            []ToolRef        `json:"tools,omitempty"`
	DisabledTools    []string         `json:"disabled_tools,omitempty"`
	Instructions     string           `json:"instructions,omitempty"`
	InstructionsHash string           `json:"instructions_hash"`
	MemoryFragments  []string         `json:"memory_fragments,omitempty"`
	Env              EnvState         `json:"env"`
	Reason           string           `json:"reason,omitempty"`
	RecoveredSkills  []RecoveredSkill `json:"recovered_skills,omitempty"`
}

// ContextDelta is an append-only structured state patch committed at the tail
// of a branch on a RoleInjection Node. The corresponding model-visible prose
// is frozen in Node.Parts (nil when only SetInstructions changed).
type ContextDelta struct {
	AddTools         []ToolRef        `json:"add_tools,omitempty"`
	DisableTools     []string         `json:"disable_tools,omitempty"`
	EnableTools      []string         `json:"enable_tools,omitempty"`
	SetInstructions  *string          `json:"set_instructions,omitempty"`
	InstructionsHash string           `json:"instructions_hash,omitempty"`
	SkillsAdded      []SkillSummary   `json:"skills_added,omitempty"`
	SkillsUpdated    []SkillSummary   `json:"skills_updated,omitempty"`
	SkillsRemoved    []string         `json:"skills_removed,omitempty"`
	AgentsAdded      []PresetSummary  `json:"agents_added,omitempty"`
	AgentsUpdated    []PresetSummary  `json:"agents_updated,omitempty"`
	AgentsRemoved    []string         `json:"agents_removed,omitempty"`
	CloudSpace       *CloudSpaceState `json:"cloud_space,omitempty"`
	WebMonth         string           `json:"web_month,omitempty"`
}

// InstructionsHash returns the hex sha256 digest of system instructions.
func InstructionsHash(instructions string) string {
	sum := sha256.Sum256([]byte(instructions))
	return hex.EncodeToString(sum[:])
}

// SkillContentHash returns the hex sha256 digest of a rendered <skill_content> block.
func SkillContentHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// InstructionsHash resolves the effective instructions digest defined by n (a
// non-superseded ContextEpoch, or a non-superseded ContextDelta with
// SetInstructions != nil). ok is false for all other nodes.
func (n Node) InstructionsHash() (string, bool) {
	if n.Superseded {
		return "", false
	}
	if n.ContextEpoch != nil {
		if n.ContextEpoch.InstructionsHash != "" {
			return n.ContextEpoch.InstructionsHash, true
		}
		return InstructionsHash(n.ContextEpoch.Instructions), true
	}
	if n.ContextDelta != nil && n.ContextDelta.SetInstructions != nil {
		if n.ContextDelta.InstructionsHash != "" {
			return n.ContextDelta.InstructionsHash, true
		}
		return InstructionsHash(*n.ContextDelta.SetInstructions), true
	}
	return "", false
}
