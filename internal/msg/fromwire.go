package msg

import (
	"fmt"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// FromWire restores the message of a stored node. Extras whose key is no
// longer registered in r are dropped and counted. Meta.Kind is always set.
func FromWire(r *wire.Registry, n wire.Node) (Node, error) {
	extra, err := r.Decode(n.Extras)
	if err != nil {
		return Node{}, fmt.Errorf("node %s: %w", n.ID, err)
	}
	if n.Extras.Origin != "" {
		if extra == nil {
			extra = map[string]any{}
		}
		extra[OriginKey] = n.Extras.Origin
	}
	out := Node{ID: n.ID, Meta: NodeMeta{Kind: n.Role, Origin: n.Origin, Annotations: n.Annotations, Notices: n.Notices,
		Incomplete: n.Incomplete, Superseded: n.Superseded, ClientID: n.ClientID, Usage: n.Usage,
		FinishReason: n.FinishReason, ReasoningMs: n.ReasoningMs, Timing: n.Timing, Display: n.Display}}
	var m *schema.Message
	switch n.Role {
	case wire.RoleUser, wire.RoleInjection:
		m, err = inputMessage(schema.User, n.Parts)
	case wire.RoleAssistant:
		m, err = assistantMessage(n.Parts)
	case wire.RoleTool:
		m, err = toolMessage(&out.Meta, n.Parts)
	default:
		err = fmt.Errorf("%w: role %q", ErrUnsupported, n.Role)
	}
	if err != nil {
		return Node{}, fmt.Errorf("node %s: %w", n.ID, err)
	}
	m.Extra = extra
	out.Msg = m
	return out, nil
}

// UserInput is the user message of input content: text, images and
// files, as FromWire restores a user node holding it. Input carries no
// provider Extras, so it needs no registry.
func UserInput(parts wire.Parts) (*schema.Message, error) {
	return inputMessage(schema.User, parts)
}

func inputMessage(role schema.RoleType, parts wire.Parts) (*schema.Message, error) {
	m := &schema.Message{Role: role}
	if len(parts) == 1 {
		if t, ok := parts[0].(wire.Text); ok {
			m.Content = t.Text
			return m, nil
		}
	}
	in, err := inputMultiOf(parts)
	m.UserInputMultiContent = in
	return m, err
}

func toolMessage(meta *NodeMeta, parts wire.Parts) (*schema.Message, error) {
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: tool node without a result", ErrUnsupported)
	}
	res, ok := parts[0].(wire.ToolResult)
	if !ok {
		return nil, fmt.Errorf("%w: tool node starts with %T", ErrUnsupported, parts[0])
	}
	meta.IsError = res.Status != wire.ToolOK
	if res.Status != wire.ToolOK && res.Status != wire.ToolError {
		meta.Status = res.Status
	}
	meta.Spill = res.Spill
	meta.File = res.File
	in, err := inputMultiOf(parts[1:])
	return &schema.Message{Role: schema.Tool, Content: res.Content, ToolCallID: res.CallID,
		ToolName: res.Name, UserInputMultiContent: in}, err
}

func inputMultiOf(parts wire.Parts) ([]schema.MessageInputPart, error) {
	var out []schema.MessageInputPart
	for _, p := range parts {
		switch p := p.(type) {
		case wire.Text:
			out = append(out, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: p.Text})
		case wire.Image:
			out = append(out, schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: imagePart(p)}})
		case wire.File:
			out = append(out, schema.MessageInputPart{Type: schema.ChatMessagePartTypeFileURL,
				File: &schema.MessageInputFile{MessagePartCommon: blobPart(p.Key, p.Mime), Name: p.Name}})
		default:
			return nil, fmt.Errorf("%w: %T in input content", ErrUnsupported, p)
		}
	}
	return out, nil
}

// assistantMessage uses Content and ReasoningContent when they say
// everything (at most one unsigned reasoning, then at most one text) and
// AssistantGenMultiContent otherwise. Tool calls follow the content.
func assistantMessage(parts wire.Parts) (*schema.Message, error) {
	m := &schema.Message{Role: schema.Assistant}
	var body wire.Parts
	for _, p := range parts {
		switch p := p.(type) {
		case wire.ToolCall:
			m.ToolCalls = append(m.ToolCalls, schema.ToolCall{ID: p.CallID, Type: "function", Index: p.Index,
				Function: schema.FunctionCall{Name: p.Name, Arguments: p.Args}})
		case wire.Text, wire.Reasoning, wire.Image:
			body = append(body, p)
		default:
			return nil, fmt.Errorf("%w: %T in assistant content", ErrUnsupported, p)
		}
	}
	if reasoning, text, ok := simpleBody(body); ok {
		m.ReasoningContent, m.Content = reasoning, text
		return m, nil
	}
	for _, p := range body {
		var op schema.MessageOutputPart
		switch p := p.(type) {
		case wire.Text:
			op = schema.MessageOutputPart{Type: schema.ChatMessagePartTypeText, Text: p.Text}
		case wire.Reasoning:
			op = schema.MessageOutputPart{Type: schema.ChatMessagePartTypeReasoning,
				Reasoning: &schema.MessageOutputReasoning{Text: p.Text, Signature: p.Signature}}
		case wire.Image:
			op = schema.MessageOutputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageOutputImage{MessagePartCommon: blobPart(p.Key, p.Mime)}}
		}
		m.AssistantGenMultiContent = append(m.AssistantGenMultiContent, op)
	}
	return m, nil
}

func simpleBody(body wire.Parts) (reasoning, text string, ok bool) {
	i := 0
	if i < len(body) {
		if r, isR := body[i].(wire.Reasoning); isR && r.Signature == "" && r.Text != "" {
			reasoning = r.Text
			i++
		}
	}
	if i < len(body) {
		if t, isT := body[i].(wire.Text); isT && t.Text != "" {
			text = t.Text
			i++
		}
	}
	return reasoning, text, i == len(body)
}

// imagePart is an input image as its blob reference, or its inline bytes
// when its store failed.
func imagePart(p wire.Image) schema.MessagePartCommon {
	if p.Data != "" {
		data := p.Data
		return schema.MessagePartCommon{Base64Data: &data, MIMEType: p.Mime}
	}
	return blobPart(p.Key, p.Mime)
}

func blobPart(key, mime string) schema.MessagePartCommon {
	u := BlobURL(key)
	return schema.MessagePartCommon{URL: &u, MIMEType: mime}
}
