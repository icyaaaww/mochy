// Package msg is the in-memory message language bound to eino: aliases of
// the schema types the agent loop and tools pass around, Node (a message
// with its history identity), and the conversion to and from the stored
// format of msg/wire. Conversion happens only in conversation/data,
// conversation's and legacy's imports, run's loop, run's HTTP input (user
// parts arrive in the stored shape) and host/compat's old-protocol
// translation, so an eino upgrade
// changes ToWire and FromWire and nothing that is stored. Domains never
// import this package; they use msg/wire.
package msg

import (
	"encoding/json"
	"errors"
	"maps"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

type (
	Message           = schema.Message
	RoleType          = schema.RoleType
	ToolCall          = schema.ToolCall
	FunctionCall      = schema.FunctionCall
	MessageInputPart  = schema.MessageInputPart
	MessageOutputPart = schema.MessageOutputPart
	MessageInputImage = schema.MessageInputImage
	MessagePartCommon = schema.MessagePartCommon
)

// NodeMeta is what history knows about a message beyond its content. Kind
// is the wire role; it may be left empty for user, assistant and tool
// messages and is required for injections, which the model sees as user
// messages. IsError, Status, Spill and File apply to tool results only;
// Status is set only for a settlement IsError cannot say (interrupted,
// cancelled), and IsError is then true; File is
// the file state the call observed, kept with the node so a later run can
// restore its read witness. Notices apply to injections only: the file
// change notices the injection delivered. Incomplete, ClientID, Usage,
// FinishReason, ReasoningMs and Display are those of wire.Node; Display is
// never sent to a model.
type NodeMeta struct {
	Kind         wire.Role
	Origin       wire.Origin
	Annotations  wire.Annotations
	IsError      bool
	Status       wire.ToolStatus
	Spill        *tool.SpillRef
	File         *tool.FileState
	Notices      []tool.FileNotice
	Incomplete   bool
	Superseded   bool
	ClientID     string
	Usage        *wire.TokenUsage
	FinishReason string
	Timing       wire.ContentTiming
	ReasoningMs  int64
	Display      json.RawMessage
}

// Node is a message in a branch's history.
type Node struct {
	ID   kernel.NodeID
	Meta NodeMeta
	Msg  *schema.Message
}

// ErrUnsupported: the message has content history cannot store (a system
// message, audio or video, a foreign media URL, a role that contradicts its
// kind), or a stored node has parts its role cannot carry. An image whose
// store failed is stored inline as base64, not rejected.
var ErrUnsupported = errors.New("msg: content not representable in history")

// OriginKey is the Extra key naming the model endpoint that produced a
// message. Provider Extras travel back only to that origin.
const OriginKey = "mochy.origin"

// UntimedStreamKey, in the first frame's Extra, marks a stream cut from a
// whole reply after the fact: the gaps between its frames say nothing about
// how long the model thought, so its round records no thinking time. The
// loop takes the mark off; it is never stored.
const UntimedStreamKey = "_untimed_stream"

// OriginOf returns the origin recorded on m.
func OriginOf(m *schema.Message) string {
	s, _ := m.Extra[OriginKey].(string)
	return s
}

// StripForeign removes m's Extra unless it was produced by origin, so one
// provider's signatures are never sent to another. It returns m when there
// is nothing to strip and a shallow copy otherwise.
func StripForeign(m *schema.Message, origin string) *schema.Message {
	if len(m.Extra) == 0 || OriginOf(m) == origin {
		return m
	}
	c := *m
	c.Extra = nil
	return &c
}

// BlobKeyExtra is the part-level Extra key holding the server's internal
// object key for a stored image or file. MessagePartCommon.URL always holds
// a fetchable URL (never an internal key); model/app and client-facing
// encoders clear this key before emitting or sending parts externally.
const BlobKeyExtra = "mochy.blob_key"

// InputBlobKey returns the stored blob key recorded on an input part.
func InputBlobKey(p schema.MessageInputPart) (string, bool) {
	return blobKeyFrom(p.Extra)
}

// SetInputBlobKey sets the stored blob key on an input part without mutating
// any previously shared Extra map.
func SetInputBlobKey(p *schema.MessageInputPart, key string) {
	p.Extra = setBlobKeyExtra(p.Extra, key)
}

// ClearInputBlobKey removes the stored blob key from an input part without
// mutating any previously shared Extra map.
func ClearInputBlobKey(p *schema.MessageInputPart) {
	p.Extra = clearBlobKeyExtra(p.Extra)
}

// OutputBlobKey returns the stored blob key recorded on an output part.
func OutputBlobKey(p schema.MessageOutputPart) (string, bool) {
	return blobKeyFrom(p.Extra)
}

// SetOutputBlobKey sets the stored blob key on an output part without mutating
// any previously shared Extra map.
func SetOutputBlobKey(p *schema.MessageOutputPart, key string) {
	p.Extra = setBlobKeyExtra(p.Extra, key)
}

// ClearOutputBlobKey removes the stored blob key from an output part without
// mutating any previously shared Extra map.
func ClearOutputBlobKey(p *schema.MessageOutputPart) {
	p.Extra = clearBlobKeyExtra(p.Extra)
}

// ToolImagePart builds a tool output image part referencing a stored blob key.
func ToolImagePart(key, mime string) schema.ToolOutputPart {
	return schema.ToolOutputPart{
		Type:  schema.ToolPartTypeImage,
		Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{MIMEType: mime}},
		Extra: map[string]any{BlobKeyExtra: key},
	}
}

// ToolBlobKey returns the stored blob key recorded on a tool output part.
func ToolBlobKey(p schema.ToolOutputPart) (string, bool) {
	return blobKeyFrom(p.Extra)
}

func blobKeyFrom(extra map[string]any) (string, bool) {
	k, ok := extra[BlobKeyExtra].(string)
	if !ok || k == "" {
		return "", false
	}
	return k, true
}

func setBlobKeyExtra(extra map[string]any, key string) map[string]any {
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]any{}
	}
	out[BlobKeyExtra] = key
	return out
}

func clearBlobKeyExtra(extra map[string]any) map[string]any {
	if _, ok := extra[BlobKeyExtra]; !ok {
		return extra
	}
	if len(extra) == 1 {
		return nil
	}
	out := maps.Clone(extra)
	delete(out, BlobKeyExtra)
	return out
}
