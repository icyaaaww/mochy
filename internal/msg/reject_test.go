package msg

import (
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

func TestToWireRejects(t *testing.T) {
	foreign := "https://example.com/a.png"
	cases := []struct {
		name string
		n    Node
	}{
		{"system", Node{Msg: &schema.Message{Role: schema.System, Content: "x"}}},
		{"unknown role", Node{Msg: &schema.Message{Role: "critic"}}},
		{"kind contradicts role", Node{Meta: NodeMeta{Kind: wire.RoleTool}, Msg: &schema.Message{Role: schema.User}}},
		{"injection from assistant", Node{Meta: NodeMeta{Kind: wire.RoleInjection}, Msg: &schema.Message{Role: schema.Assistant}}},
		{"is error on user", Node{Meta: NodeMeta{IsError: true}, Msg: &schema.Message{Role: schema.User}}},
		{"status on user", Node{Meta: NodeMeta{Status: wire.ToolCancelled, IsError: true}, Msg: &schema.Message{Role: schema.User}}},
		{"interrupted without is error", Node{Meta: NodeMeta{Status: wire.ToolInterrupted},
			Msg: &schema.Message{Role: schema.Tool, ToolCallID: "c"}}},
		{"status ok spelled out", Node{Meta: NodeMeta{Status: wire.ToolOK}, Msg: &schema.Message{Role: schema.Tool, ToolCallID: "c"}}},
		{"spill on assistant", Node{Meta: NodeMeta{Spill: &tool.SpillRef{}}, Msg: &schema.Message{Role: schema.Assistant}}},
		{"foreign url", Node{Msg: &schema.Message{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{URL: &foreign}}}}}}},
		{"audio", Node{Msg: &schema.Message{Role: schema.User, UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeAudioURL}}}}},
		{"content and multi", Node{Msg: &schema.Message{Role: schema.User, Content: "x",
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeText, Text: "y"}}}}},
		{"deprecated multi", Node{Msg: &schema.Message{Role: schema.User,
			//lint:ignore SA1019 the rejection of the deprecated field is what this case tests
			MultiContent: []schema.ChatMessagePart{{Type: schema.ChatMessagePartTypeText, Text: "x"}}}}},
		{"tool calls on user", Node{Msg: &schema.Message{Role: schema.User, ToolCalls: []schema.ToolCall{{ID: "c"}}}}},
		{"assistant both forms", Node{Msg: &schema.Message{Role: schema.Assistant, Content: "x",
			AssistantGenMultiContent: []schema.MessageOutputPart{{Type: schema.ChatMessagePartTypeText, Text: "y"}}}}},
		{"assistant input content", Node{Msg: &schema.Message{Role: schema.Assistant,
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeText}}}}},
		{"assistant audio", Node{Msg: &schema.Message{Role: schema.Assistant,
			AssistantGenMultiContent: []schema.MessageOutputPart{{Type: schema.ChatMessagePartTypeAudioURL}}}}},
		{"tool without call id", Node{Msg: &schema.Message{Role: schema.Tool, Content: "x"}}},
		{"tool with reasoning", Node{Msg: &schema.Message{Role: schema.Tool, ToolCallID: "c", ReasoningContent: "r"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.n.ID = "n"
			if _, err := ToWire(newRegistry(t), c.n); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want ErrUnsupported", err)
			}
		})
	}
}

func TestFromWireRejects(t *testing.T) {
	cases := []struct {
		name string
		n    wire.Node
	}{
		{"unknown role", wire.Node{Role: "system"}},
		{"tool without result", wire.Node{Role: wire.RoleTool}},
		{"tool starting with text", wire.Node{Role: wire.RoleTool, Parts: wire.Parts{wire.Text{Text: "x"}}}},
		{"result in user content", wire.Node{Role: wire.RoleUser,
			Parts: wire.Parts{wire.Text{Text: "a"}, wire.ToolResult{CallID: "c"}}}},
		{"reasoning in user content", wire.Node{Role: wire.RoleUser, Parts: wire.Parts{wire.Reasoning{Text: "r"}}}},
		{"file in assistant content", wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.File{Key: "k"}}}},
		{"result in assistant content", wire.Node{Role: wire.RoleAssistant, Parts: wire.Parts{wire.ToolResult{}}}},
		{"two results", wire.Node{Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c1"}, wire.ToolResult{CallID: "c2"}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.n.ID = "n"
			if _, err := FromWire(newRegistry(t), c.n); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("err = %v, want ErrUnsupported", err)
			}
		})
	}
}

func TestExtraCodecFailure(t *testing.T) {
	r := newRegistry(t)
	_, err := ToWire(r, Node{ID: "n", Msg: &schema.Message{Role: schema.Assistant, Extra: map[string]any{"thought": 1}}})
	if err == nil {
		t.Fatal("wrongly typed registered Extra was stored")
	}
}
