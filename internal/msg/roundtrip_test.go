package msg

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
)

type thought struct {
	Sig string `json:"sig"`
}

func newRegistry(t *testing.T) *wire.Registry {
	t.Helper()
	r := wire.NewRegistry()
	if err := r.Register("thought", wire.JSONCodec[thought]()); err != nil {
		t.Fatal(err)
	}
	return r
}

func ptr(s string) *string { return &s }

func img(key string) *schema.MessageInputImage {
	return &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{URL: ptr(BlobURL(key)), MIMEType: "image/png"}}
}

func call(id, name, args string) schema.ToolCall {
	return schema.ToolCall{ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args}}
}

func indexed(c schema.ToolCall, i int) schema.ToolCall {
	c.Index = &i
	return c
}

// roundTrips are messages in the canonical form FromWire returns.
var roundTrips = []struct {
	name string
	n    Node
}{
	{"user text", Node{ID: "u1", Meta: NodeMeta{Kind: wire.RoleUser, Origin: wire.Origin{Run: "r"}},
		Msg: &schema.Message{Role: schema.User, Content: "hello"}}},
	{"user with client id", Node{ID: "u3", Meta: NodeMeta{Kind: wire.RoleUser, ClientID: "1791459865651"},
		Msg: &schema.Message{Role: schema.User, Content: "hi"}}},
	{"assistant incomplete with usage and display", Node{ID: "a4", Meta: NodeMeta{Kind: wire.RoleAssistant, Incomplete: true,
		Usage:   &wire.TokenUsage{Input: 10, CacheRead: 4, Output: 3, Total: 13},
		Display: json.RawMessage(`{"k":1}`)}, Msg: &schema.Message{Role: schema.Assistant, Content: "par"}}},
	{"assistant finish reason", Node{ID: "a5", Meta: NodeMeta{Kind: wire.RoleAssistant, FinishReason: "stop"},
		Msg: &schema.Message{Role: schema.Assistant, Content: "done"}}},
	{"assistant reasoning time", Node{ID: "a6", Meta: NodeMeta{Kind: wire.RoleAssistant, ReasoningMs: 2300},
		Msg: &schema.Message{Role: schema.Assistant, ReasoningContent: "hmm", Content: "done"}}},
	{"user empty", Node{ID: "u0", Meta: NodeMeta{Kind: wire.RoleUser}, Msg: &schema.Message{Role: schema.User}}},
	{"user multimodal", Node{ID: "u2", Meta: NodeMeta{Kind: wire.RoleUser}, Msg: &schema.Message{Role: schema.User,
		UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeText, Text: "look"},
			{Type: schema.ChatMessagePartTypeImageURL, Image: img("o/img1")},
			{Type: schema.ChatMessagePartTypeFileURL, File: &schema.MessageInputFile{Name: "a.pdf",
				MessagePartCommon: schema.MessagePartCommon{URL: ptr(BlobURL("o/f1")), MIMEType: "application/pdf"}}},
		}}}},
	// An image whose store failed is kept inline as base64 (old
	// UploadForStorage), beside a stored one.
	{"user inline image", Node{ID: "u4", Meta: NodeMeta{Kind: wire.RoleUser}, Msg: &schema.Message{Role: schema.User,
		UserInputMultiContent: []schema.MessageInputPart{
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{Base64Data: ptr("aGk="), MIMEType: "image/png"}}},
			{Type: schema.ChatMessagePartTypeImageURL, Image: img("o/img2")},
		}}}},
	{"injection", Node{ID: "i1", Meta: NodeMeta{Kind: wire.RoleInjection,
		Annotations: wire.Annotations{Sources: []wire.SourceID{"mem:1"}}},
		Msg: &schema.Message{Role: schema.User, Content: "remember"}}},
	{"assistant simple", Node{ID: "a1", Meta: NodeMeta{Kind: wire.RoleAssistant, Origin: wire.Origin{Run: "r"}},
		Msg: &schema.Message{Role: schema.Assistant, ReasoningContent: "hmm", Content: "done",
			ToolCalls: []schema.ToolCall{call("c1", "Read", `{"p":"a"}`), call("c2", "Grep", `{}`)},
			Extra:     map[string]any{OriginKey: "anthropic:ch1", "thought": thought{"s1"}}}}},
	{"assistant calls only", Node{ID: "a2", Meta: NodeMeta{Kind: wire.RoleAssistant},
		Msg: &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{call("c3", "Bash", `{"cmd":"ls"}`)}}}},
	// The stream index is the provider's, kept as sent: 0 stays 0, a number
	// other than the call's place stays, and a call the provider gave none
	// stays without one.
	{"assistant calls with stream index", Node{ID: "a7", Meta: NodeMeta{Kind: wire.RoleAssistant},
		Msg: &schema.Message{Role: schema.Assistant, ToolCalls: []schema.ToolCall{
			indexed(call("c4", "Read", `{}`), 0), indexed(call("c5", "Grep", `{}`), 3), call("c6", "Bash", `{}`)}}}},
	{"assistant multi", Node{ID: "a3", Meta: NodeMeta{Kind: wire.RoleAssistant}, Msg: &schema.Message{Role: schema.Assistant,
		AssistantGenMultiContent: []schema.MessageOutputPart{
			{Type: schema.ChatMessagePartTypeReasoning, Reasoning: &schema.MessageOutputReasoning{Text: "t", Signature: "sig"}},
			{Type: schema.ChatMessagePartTypeText, Text: "here"},
			{Type: schema.ChatMessagePartTypeImageURL, Image: &schema.MessageOutputImage{
				MessagePartCommon: schema.MessagePartCommon{URL: ptr(BlobURL("o/gen1")), MIMEType: "image/webp"}}},
		}}}},
	{"tool ok spilled", Node{ID: "t1", Meta: NodeMeta{Kind: wire.RoleTool, Spill: &tool.SpillRef{Path: "/s/e", Bytes: 70000}},
		Msg: &schema.Message{Role: schema.Tool, Content: "preview", ToolCallID: "c1", ToolName: "Read"}}},
	{"tool error with image", Node{ID: "t2", Meta: NodeMeta{Kind: wire.RoleTool, IsError: true},
		Msg: &schema.Message{Role: schema.Tool, Content: "partial", ToolCallID: "c2", ToolName: "Read",
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeImageURL, Image: img("o/shot")}}}}},
}

func TestRoundTrip(t *testing.T) {
	for _, c := range roundTrips {
		t.Run(c.name, func(t *testing.T) {
			r := newRegistry(t)
			w, err := ToWire(r, c.n)
			if err != nil {
				t.Fatal(err)
			}
			back, err := FromWire(r, w)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back, c.n) {
				t.Fatalf("FromWire(ToWire(n)) =\n%#v\nwant\n%#v", back.Msg, c.n.Msg)
			}
			again, err := ToWire(r, back)
			if err != nil || !reflect.DeepEqual(again, w) {
				t.Fatalf("ToWire is not stable: %#v, %v; want %#v", again, err, w)
			}
			if r.Dropped() != 0 {
				t.Fatalf("Dropped = %d, want 0", r.Dropped())
			}
		})
	}
}

// TestRoundTripThroughStorage goes through the stored bytes and Upcast, as
// AppendMessages and ReadMessages do.
func TestRoundTripThroughStorage(t *testing.T) {
	r := newRegistry(t)
	for _, c := range roundTrips {
		w, err := ToWire(r, c.n)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		raw, err := wire.Encode(w)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var stored wire.RawEntry
		if err := json.Unmarshal(b, &stored); err != nil {
			t.Fatal(err)
		}
		e, err := wire.Upcast(stored)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		back, err := FromWire(r, e.(wire.Node))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(back, c.n) {
			t.Errorf("%s: stored round trip =\n%#v\nwant\n%#v", c.name, back.Msg, c.n.Msg)
		}
	}
}

// A reply that thought and then generated content (a Gemini image round
// that thinks) keeps its thinking, then the generated parts, in order,
// with the tool calls after; read back it is the canonical parts form,
// whose stored form is the same again, through the stored bytes too.
func TestReasoningBeforeGeneratedParts(t *testing.T) {
	r := newRegistry(t)
	image := &schema.MessageOutputImage{MessagePartCommon: schema.MessagePartCommon{URL: ptr(BlobURL("o/gen2")), MIMEType: "image/png"}}
	n := Node{ID: "a7", Meta: NodeMeta{Kind: wire.RoleAssistant}, Msg: &schema.Message{Role: schema.Assistant,
		ReasoningContent: "plan the picture",
		AssistantGenMultiContent: []schema.MessageOutputPart{
			{Type: schema.ChatMessagePartTypeText, Text: "a red circle"},
			{Type: schema.ChatMessagePartTypeImageURL, Image: image},
		},
		ToolCalls: []schema.ToolCall{call("c9", "Save", `{}`)}}}
	w, err := ToWire(r, n)
	if err != nil {
		t.Fatal(err)
	}
	want := wire.Parts{wire.Reasoning{Text: "plan the picture"}, wire.Text{Text: "a red circle"},
		wire.Image{Key: "o/gen2", Mime: "image/png"}, wire.ToolCall{CallID: "c9", Name: "Save", Args: `{}`}}
	if !reflect.DeepEqual(w.Parts, want) {
		t.Fatalf("parts = %#v, want %#v", w.Parts, want)
	}
	back, err := FromWire(r, w)
	if err != nil {
		t.Fatal(err)
	}
	m := back.Msg
	if m.ReasoningContent != "" || m.Content != "" || len(m.AssistantGenMultiContent) != 3 ||
		m.AssistantGenMultiContent[0].Reasoning == nil || m.AssistantGenMultiContent[0].Reasoning.Text != "plan the picture" ||
		m.AssistantGenMultiContent[1].Text != "a red circle" || m.AssistantGenMultiContent[2].Image == nil ||
		len(m.ToolCalls) != 1 {
		t.Fatalf("read back %#v", m)
	}
	again, err := ToWire(r, back)
	if err != nil || !reflect.DeepEqual(again, w) {
		t.Fatalf("ToWire is not stable: %#v, %v; want %#v", again, err, w)
	}
	raw, err := wire.Encode(w)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	var stored wire.RawEntry
	if err := json.Unmarshal(b, &stored); err != nil {
		t.Fatal(err)
	}
	e, err := wire.Upcast(stored)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(e.(wire.Node).Parts, want) {
		t.Fatalf("stored parts = %#v", e.(wire.Node).Parts)
	}
}
