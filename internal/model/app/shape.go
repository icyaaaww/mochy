package app

import (
	"slices"
	"strings"

	"github.com/cloudwego/eino/schema"
)

// shapeForModel gives every message the one shape it is sent in (chat row
// 56, old 447485f prepareMessagesForModel): a user message with a non-text
// part sends its parts and no Content; one with text parts only sends them
// joined as Content; any other role but a tool result sends input parts as
// text, and an assistant reply with an image (which no wire format takes
// back) sends its text and reasoning only. A message never carries both
// Content and parts. Changed messages are
// copies; input is not modified.
func shapeForModel(input []*schema.Message) []*schema.Message {
	out := input
	copied := false
	for i, m := range input {
		s, changed := shapeMessage(m)
		if !changed {
			continue
		}
		if !copied {
			out, copied = slices.Clone(input), true
		}
		out[i] = s
	}
	return out
}

func shapeMessage(m *schema.Message) (*schema.Message, bool) {
	if m == nil {
		return m, false
	}
	switch {
	case m.Role == schema.Tool:
		return m, false
	case m.Role == schema.User && len(m.UserInputMultiContent) > 0:
		c := *m
		if hasNonText(m.UserInputMultiContent) {
			c.Content = ""
			return &c, m.Content != ""
		}
		c.Content, c.UserInputMultiContent = joinInput(m), nil
		return &c, true
	case m.Role != schema.User && len(m.UserInputMultiContent) > 0:
		c := *m
		c.Content, c.UserInputMultiContent = joinInput(m), nil
		return &c, true
	case slices.ContainsFunc(m.AssistantGenMultiContent, func(p schema.MessageOutputPart) bool { return p.Image != nil }):
		c := *m
		c.Content, c.ReasoningContent, c.AssistantGenMultiContent = joinOutput(m), reasoningOf(m), nil
		return &c, true
	}
	return m, false
}

func hasNonText(ps []schema.MessageInputPart) bool {
	return slices.ContainsFunc(ps, func(p schema.MessageInputPart) bool { return p.Type != schema.ChatMessagePartTypeText })
}

// joinInput is Content when set, else the text parts joined.
func joinInput(m *schema.Message) string {
	if m.Content != "" {
		return m.Content
	}
	var b strings.Builder
	for _, p := range m.UserInputMultiContent {
		if p.Type == schema.ChatMessagePartTypeText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func joinOutput(m *schema.Message) string {
	if m.Content != "" {
		return m.Content
	}
	var b strings.Builder
	for _, p := range m.AssistantGenMultiContent {
		if p.Type == schema.ChatMessagePartTypeText {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

func reasoningOf(m *schema.Message) string {
	if m.ReasoningContent != "" {
		return m.ReasoningContent
	}
	var b strings.Builder
	for _, p := range m.AssistantGenMultiContent {
		if p.Reasoning != nil {
			b.WriteString(p.Reasoning.Text)
		}
	}
	return b.String()
}
