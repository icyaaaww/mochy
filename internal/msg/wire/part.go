package wire

import (
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/tool"
)

// Part is one piece of a node's content: Text, Reasoning, Image, File,
// ToolCall or ToolResult. Images and files are blob keys; only an image
// whose store failed keeps its bytes inline.
type Part interface{ part() }

type Text struct{ Text string }

// Reasoning is model thinking; Signature is the provider's proof that lets
// the thinking be sent back.
type Reasoning struct{ Text, Signature string }

// Image is a stored image by Key, or, when storing it failed, its bytes
// inline as standard base64 Data and no Key (old ImageURLConverter kept
// the base64 then). An inline-only image has no attachment reference.
//
// SourceRef, on a scaled copy a tool made to look at an attachment, names
// the original that copy was made from, always the root original. QuotedRef,
// on a user image the user quoted from the conversation, names the quoted
// original; the image then carries that original's Key and Mime. Both are
// stored as {node, idx}, never as an attachment:/ string.
type Image struct {
	Key       string
	FileID    string
	Size      int64
	Mime      string
	Data      string
	SourceRef resourceuri.AttachmentRef
	QuotedRef resourceuri.AttachmentRef
}

type File struct {
	Key      string
	FileID   string
	Name     string
	Mime     string
	Size     int64
	Internal bool
}

// ToolCall is a call the model made. Args is the raw JSON argument text.
// Index is the place the provider's stream gave the call, nil when it gave
// none (a reply that was not streamed). It is kept as the provider sent it,
// not derived from the call's place in Parts, so a history shows what the
// provider said and never a number nobody sent.
type ToolCall struct {
	CallID, Name, Args string
	Index              *int
}

// ToolResult settles the call CallID. Name is the called tool, which some
// providers require on the result. File is the file state the call
// observed: persisted metadata a later run restores its read witness from,
// never display content.
type ToolResult struct {
	CallID  string
	Name    string
	Status  ToolStatus
	Content string
	Spill   *tool.SpillRef
	File    *tool.FileState
}

func (Text) part()       {}
func (Reasoning) part()  {}
func (Image) part()      {}
func (File) part()       {}
func (ToolCall) part()   {}
func (ToolResult) part() {}

// PartJSON is the stored shape of every part, tagged by T. It is also the
// part shape of the server's own HTTP interface: history reads return it,
// an image with a preview beside its key (a fetchable url, or its bytes as
// data), and run admission takes user text and images in it, an image by
// exactly one of its key and inline data. A preview is read-only: a resent
// image names its key alone. Source and Quoted are an image's stored
// references (Image.SourceRef, Image.QuotedRef); history reads show them as
// attachment:/ references instead.
type PartJSON struct {
	T         string                    `json:"t"`
	Text      string                    `json:"text,omitempty"`
	Signature string                    `json:"sig,omitempty"`
	Key       string                    `json:"key,omitempty"`
	FileID    string                    `json:"file_id,omitempty"`
	Name      string                    `json:"name,omitempty"`
	Mime      string                    `json:"mime,omitempty"`
	Size      int64                     `json:"size,omitempty"`
	Internal  bool                      `json:"internal,omitempty"`
	Data      string                    `json:"data,omitempty"`
	Source    resourceuri.AttachmentRef `json:"source,omitzero"`
	Quoted    resourceuri.AttachmentRef `json:"quoted,omitzero"`
	CallID    string                    `json:"call,omitempty"`
	Args      string                    `json:"args,omitempty"`
	Index     *int                      `json:"idx,omitempty"`
	Status    ToolStatus                `json:"status,omitempty"`
	Spill     *tool.SpillRef            `json:"spill,omitempty"`
	File      *tool.FileState           `json:"file,omitzero"`
}

// EncodePart is p in its stored shape.
func EncodePart(p Part) (PartJSON, error) {
	switch v := p.(type) {
	case Text:
		return PartJSON{T: "text", Text: v.Text}, nil
	case Reasoning:
		return PartJSON{T: "reasoning", Text: v.Text, Signature: v.Signature}, nil
	case Image:
		return PartJSON{T: "image", Key: v.Key, FileID: v.FileID, Size: v.Size, Mime: v.Mime, Data: v.Data, Source: v.SourceRef, Quoted: v.QuotedRef}, nil
	case File:
		return PartJSON{T: "file", Key: v.Key, FileID: v.FileID, Name: v.Name, Mime: v.Mime, Size: v.Size, Internal: v.Internal}, nil
	case ToolCall:
		return PartJSON{T: "tool_call", CallID: v.CallID, Name: v.Name, Args: v.Args, Index: v.Index}, nil
	case ToolResult:
		return PartJSON{T: "tool_result", CallID: v.CallID, Name: v.Name, Status: v.Status,
			Text: v.Content, Spill: v.Spill, File: v.File}, nil
	}
	return PartJSON{}, fmt.Errorf("wire: unknown part %T", p)
}

func decodePart(j PartJSON) (Part, error) {
	switch j.T {
	case "text":
		return Text{Text: j.Text}, nil
	case "reasoning":
		return Reasoning{Text: j.Text, Signature: j.Signature}, nil
	case "image":
		return Image{Key: j.Key, FileID: j.FileID, Size: j.Size, Mime: j.Mime, Data: j.Data, SourceRef: j.Source, QuotedRef: j.Quoted}, nil
	case "file":
		return File{Key: j.Key, FileID: j.FileID, Name: j.Name, Mime: j.Mime, Size: j.Size, Internal: j.Internal}, nil
	case "tool_call":
		return ToolCall{CallID: j.CallID, Name: j.Name, Args: j.Args, Index: j.Index}, nil
	case "tool_result":
		return ToolResult{CallID: j.CallID, Name: j.Name, Status: j.Status, Content: j.Text, Spill: j.Spill, File: j.File}, nil
	}
	return nil, fmt.Errorf("%w: part type %q", ErrMalformedEntry, j.T)
}

// Parts is a node's content in order. It encodes as a JSON array of tagged
// parts.
type Parts []Part

func (ps Parts) MarshalJSON() ([]byte, error) {
	out := make([]PartJSON, len(ps))
	for i, p := range ps {
		j, err := EncodePart(p)
		if err != nil {
			return nil, err
		}
		out[i] = j
	}
	return json.Marshal(out)
}

func (ps *Parts) UnmarshalJSON(b []byte) error {
	var in []PartJSON
	if err := json.Unmarshal(b, &in); err != nil {
		return err
	}
	if len(in) == 0 {
		*ps = nil
		return nil
	}
	out := make(Parts, len(in))
	for i, j := range in {
		p, err := decodePart(j)
		if err != nil {
			return err
		}
		out[i] = p
	}
	*ps = out
	return nil
}

// SimpleAssistantBody reports whether an assistant's non-call body parts can be
// represented as flat ReasoningContent and Content strings: at most one
// unsigned non-empty Reasoning followed by at most one non-empty Text.
func SimpleAssistantBody(body Parts) (reasoning, text string, ok bool) {
	i := 0
	if i < len(body) {
		if r, isR := body[i].(Reasoning); isR && r.Signature == "" && r.Text != "" {
			reasoning = r.Text
			i++
		}
	}
	if i < len(body) {
		if t, isT := body[i].(Text); isT && t.Text != "" {
			text = t.Text
			i++
		}
	}
	return reasoning, text, i == len(body)
}
