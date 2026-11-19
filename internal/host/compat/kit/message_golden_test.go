package kit

import (
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/msg"
)

// TestMessageGolden pins the old frontend's message JSON. compat answers
// with msg.Message as is, so its keys are eino's schema tags: an eino
// upgrade that renames one fails here (principles 4.11).
func TestMessageGolden(t *testing.T) {
	url := "https://blob/u/u1/a.png"
	m := &msg.Message{Role: "assistant", Content: "ok", ReasoningContent: "think",
		UserInputMultiContent: []msg.MessageInputPart{
			{Type: "text", Text: "look"},
			{Type: "image_url", Image: &msg.MessageInputImage{MessagePartCommon: msg.MessagePartCommon{URL: &url, MIMEType: "image/png"}}},
		},
		ToolCalls: []msg.ToolCall{{ID: "c1", Type: "function", Function: msg.FunctionCall{Name: "Read", Arguments: `{"p":"x"}`}}},
		Extra:     map[string]any{"message_uid": "m1"},
	}
	const want = `{"role":"assistant","content":"ok",` +
		`"user_input_multi_content":[{"type":"text","text":"look"},{"type":"image_url","image":{"url":"https://blob/u/u1/a.png","mime_type":"image/png"}}],` +
		`"tool_calls":[{"id":"c1","type":"function","function":{"name":"Read","arguments":"{\"p\":\"x\"}"}}],` +
		`"reasoning_content":"think","extra":{"message_uid":"m1"}}` + "\n"
	rec := httptest.NewRecorder()
	JSON(rec, 200, m)
	if got := rec.Body.String(); got != want {
		t.Fatalf("message JSON =\n%s\nwant\n%s", got, want)
	}
}
