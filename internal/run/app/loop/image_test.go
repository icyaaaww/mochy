package loop_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	app "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/toolrt"
)

func customs(h *harness, name string) []json.RawMessage {
	var out []json.RawMessage
	for _, c := range h.mem.Chunks() {
		if c.Event.Type == runevent.Custom && c.Event.Name == name {
			out = append(out, c.Event.Value)
		}
	}
	return out
}

func texts(h *harness) string {
	var b strings.Builder
	for _, c := range h.mem.Chunks() {
		if c.Event.Type == runevent.TextMessageContent {
			b.WriteString(c.Event.Delta)
		}
	}
	return b.String()
}

func readResult(part schema.ToolOutputPart) toolFunc {
	return func(context.Context, toolrt.Invocation) (toolrt.Outcome, error) {
		return toolrt.Outcome{Result: &schema.ToolResult{Parts: []schema.ToolOutputPart{
			{Type: schema.ToolPartTypeText, Text: "Read image: /a.png"},
			part,
		}}}, nil
	}
}

// A tool result's image (Read on an image, memory-1#82) is stored by key on
// the result node: text in Content, the image as the only part. The next
// model call sees it, and the display gets it in tool_result_metadata.
// Inline bytes from a tool go through Attachments first.
func TestToolResultImageStoredOnNode(t *testing.T) {
	t.Parallel()
	harnesses(t, func(t *testing.T, newHarness harnessFactory) {
		data := "AAAA"
		for _, c := range []struct {
			name    string
			part    schema.ToolOutputPart
			wantKey string
		}{
			{"stored by the tool", msg.ToolImagePart("u/o1/images/a", "image/png"), "u/o1/images/a"},
			{"inline from the tool", schema.ToolOutputPart{Type: schema.ToolPartTypeImage,
				Image: &schema.ToolOutputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &data, MIMEType: "image/png"}}}, "blob-"},
		} {
			t.Run(c.name, func(t *testing.T) {
				h := newHarness(t, turn{calls: []schema.ToolCall{call("c1", "Read", `{}`)}}, turn{text: "a dot"})
				h.tool("Read", idem, readResult(c.part))
				h.mustDrive(app.Ended)
				var res *msg.Node
				for _, n := range h.mem.Nodes() {
					if n.Meta.Kind == wire.RoleTool {
						res = &n
					}
				}
				if res == nil || res.Msg.Content != "Read image: /a.png" || len(res.Msg.UserInputMultiContent) != 1 {
					t.Fatalf("result node = %+v", res)
				}
				resPart := res.Msg.UserInputMultiContent[0]
				img := resPart.Image
				key, ok := msg.InputBlobKey(resPart)
				if !ok || !strings.HasPrefix(key, c.wantKey) || img.URL != nil || img.Base64Data != nil || img.MIMEType != "image/png" {
					t.Fatalf("image = %+v", resPart)
				}
				if _, err := msg.ToWire(wire.NewRegistry(), *res); err != nil {
					t.Fatalf("node not storable: %v", err)
				}
				next := h.model.input(1)
				last := next[len(next)-1]
				if last.Role != schema.Tool || len(last.UserInputMultiContent) != 1 {
					t.Fatalf("next call saw %+v", last)
				}
				if nextKey, ok := msg.InputBlobKey(last.UserInputMultiContent[0]); !ok || nextKey != key || last.UserInputMultiContent[0].Image.URL != nil {
					t.Fatalf("next call image = %+v, want key %q", last.UserInputMultiContent[0], key)
				}
				meta := customs(h, runevent.ToolResultMetadataName)
				var m struct {
					Images []struct {
						Key      string `json:"key"`
						URL      string `json:"url"`
						MIMEType string `json:"mime_type"`
					} `json:"images"`
				}
				if len(meta) != 1 || json.Unmarshal(meta[0], &m) != nil || len(m.Images) != 1 || m.Images[0].Key != key ||
					m.Images[0].URL != "" || m.Images[0].MIMEType != "image/png" {
					t.Fatalf("metadata = %s", meta)
				}
			})
		}
	})
}
