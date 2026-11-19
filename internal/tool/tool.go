// Package tool holds the value types of the tool contract that domains may
// import: call positions, deferred results, the frozen tool selection,
// progress, spill references and tool traits. It is owned by the tools
// context; the runtime contract (Tool, Scope, Exec) lives in toolrt.
package tool

import "github.com/mochyai/mochy/internal/kernel"

// Pos is the stable position of a tool call: the call key.
type Pos = kernel.Pos

// ToolName is a tool's registered name. Its syntax rule lives in
// tools/domain.ValidName only.
type ToolName string

// DeferKind is why a tool call did not end with a result.
type DeferKind string

const (
	DeferSessionMessage DeferKind = "session_message"
	DeferBackground     DeferKind = "background"
	DeferQuestion       DeferKind = "question"
	DeferDelegation     DeferKind = "delegation"
)

// Deferred is a tool outcome that is settled later. Handle is the
// background continuation (tools/domain.EncodeHandle); Intent is what a
// question or delegation tool encoded for its owner to act on. Both are
// opaque here.
type Deferred struct {
	Kind   DeferKind     `json:"kind"`
	Exec   kernel.ExecID `json:"exec,omitempty"`
	Pos    Pos           `json:"pos"`
	Handle []byte        `json:"handle,omitempty"`
	Intent []byte        `json:"intent,omitempty"`
}

// Selection is the tool choice frozen into a run at admission. SkillPins
// maps a skill name to its pin string (source and content hash). Presets
// are the owner's described agents a delegating run may run as, in list
// order, frozen with the run so every attempt shows the model the same
// catalog.
type Selection struct {
	Mode      string            `json:"mode,omitempty"`
	Groups    []string          `json:"groups,omitempty"`
	SkillPins map[string]string `json:"skill_pins,omitempty"`
	Presets   []Preset          `json:"presets,omitempty"`
}

// Preset is one saved agent of a run's catalog.
type Preset struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

// Progress is a running tool's transfer progress. A zero Total or
// TotalBytes means not known yet. Round is a sub-agent's model round.
type Progress struct {
	Done       int   `json:"done"`
	Total      int   `json:"total"`
	Bytes      int64 `json:"bytes"`
	TotalBytes int64 `json:"total_bytes"`
	Round      int   `json:"round,omitempty"`
}

// ProcessRead is how far a call read the output of the command Session
// runs, the background task a later read continues from: up to Offset,
// and its exit when Exit. It commits with the call's result.
type ProcessRead struct {
	Session kernel.ExecID
	Offset  int64
	Exit    bool
}

// SpillRef points at a tool result that was too long for the model and was
// written in full to Path in the call's world.
type SpillRef struct {
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}
