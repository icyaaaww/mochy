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

// GenerateImage names the tool whose receipt refers to its own images.
const GenerateImage = "generate_image"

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

// Selection is the tool choice of a run: Mode, enabled Groups, the
// explicit Skills allowlist, whether the main model accepts image inputs
// (an agent run whose model does gets Read for attachment:/ references),
// and the frozen image generation model for the image group. Live skill catalogs and saved agent
// presets are reconciled at round boundaries rather than frozen here.
type Selection struct {
	Mode              string   `json:"mode,omitempty"`
	Groups            []string `json:"groups,omitempty"`
	Skills            []string `json:"skills,omitempty"`
	MainAcceptsImages bool     `json:"main_accepts_images,omitempty"`
	ImageModel        string   `json:"image_model,omitempty"`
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
