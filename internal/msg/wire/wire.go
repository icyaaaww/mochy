// Package wire is Mochy's own versioned format for persisted conversation
// history: log entries, their parts, the upcaster that reads old versions,
// the Extras registry, the read models built from a branch log, and the
// facts conversation publishes. It imports no third-party module, so an
// eino upgrade never changes what is stored; package msg converts between
// these values and eino's schema.Message. Owned by the conversation context.
package wire

import (
	"errors"
	"strconv"

	"github.com/mochyai/mochy/internal/kernel"
)

// Errors other contexts tell apart. conversation/domain aliases them.
var (
	ErrTreeNotFound     = errors.New("wire: tree not found")
	ErrBranchDeleted    = errors.New("wire: branch deleted")
	ErrSeqConflict      = errors.New("wire: seq conflict")
	ErrForkPointInvalid = errors.New("wire: fork point not on parent path")

	// ErrUnknownEntryVersion: a stored entry or fact has a version newer
	// than this build knows, or one with no upcaster.
	ErrUnknownEntryVersion = errors.New("wire: unknown entry version")
	// ErrMalformedEntry: a stored entry or fact does not decode.
	ErrMalformedEntry = errors.New("wire: malformed entry")
)

// NodeRef is the physical position of a log entry: its branch and seq.
type NodeRef struct {
	Branch kernel.BranchID `json:"branch"`
	Seq    kernel.Seq      `json:"seq"`
}

// FormatRef is r as text, "branch:seq", or "" for the zero ref: the form a
// segment id and an error message name a position in.
func FormatRef(r NodeRef) string {
	if r == (NodeRef{}) {
		return ""
	}
	return string(r.Branch) + ":" + strconv.FormatInt(int64(r.Seq), 10)
}

// BranchKind tells a user branch from the branch of a delegated sub-agent.
type BranchKind string

const (
	BranchUser     BranchKind = "user"
	BranchDelegate BranchKind = "delegate"
)

// Role is who produced a node. Injection nodes carry context a contributor
// added before a run (memory, notices); the model sees them as user input.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
	RoleInjection Role = "injection"
)

// ToolStatus is how a tool call was settled. Cancelled means the user
// stopped the run; interrupted means takeover, crash or a dangling call.
type ToolStatus string

const (
	ToolOK          ToolStatus = "ok"
	ToolError       ToolStatus = "error"
	ToolInterrupted ToolStatus = "interrupted"
	ToolCancelled   ToolStatus = "cancelled"
)

// SourceID names an external source a node's content came from.
type SourceID string

// Origin is the run that produced a node; imported nodes have none. On an
// assistant node Agent is the preset id, Mode the agent mode, Model the
// catalog model name the run was configured with and Upstream the model
// name of the channel that served the reply (absent on nodes written
// before it was recorded). AgentName is set only on an imported node whose
// old agent the owner does not have: the name the old history showed for
// it, which can no longer change.
type Origin struct {
	Run       kernel.RunID `json:"run,omitempty"`
	Agent     string       `json:"agent,omitempty"`
	AgentName string       `json:"agent_name,omitempty"`
	Mode      string       `json:"mode,omitempty"`
	Model     string       `json:"model,omitempty"`
	Upstream  string       `json:"upstream,omitempty"`
}

// ModeAgent and ModeChat are the Origin.Mode of a run in agent and in
// chat mode.
const (
	ModeAgent = "agent"
	ModeChat  = "chat"
)

// Annotations are facts about a node that rules read without reading its
// content. Sources records external provenance carried on tool results and
// session reads.
type Annotations struct {
	Sources []SourceID `json:"sources,omitempty"`
}

// TitleSource tells a title the user or agent set from an automatic one.
type TitleSource string

const (
	TitleAuto TitleSource = "auto"
	TitleTool TitleSource = "tool"
	TitleUser TitleSource = "user"
)

// TitleSourceRank returns the write precedence of s: empty (0) < auto (1) <
// tool (2) < user (3). Unknown non-empty sources rank as auto so older/newer
// readers stay compatible.
func TitleSourceRank(s TitleSource) int {
	switch s {
	case "":
		return 0
	case TitleAuto:
		return 1
	case TitleTool:
		return 2
	case TitleUser:
		return 3
	default:
		return 1
	}
}
