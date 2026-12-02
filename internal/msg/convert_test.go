package msg

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// TestToWireNormalizes covers inputs that are not in canonical form: they
// store the same content and read back canonical.
func TestToWireNormalizes(t *testing.T) {
	cases := []struct {
		name string
		in   Node
		want wire.Parts
	}{
		{"kind derived from role", Node{ID: "n", Msg: &schema.Message{Role: schema.User, Content: "x"}},
			wire.Parts{wire.Text{Text: "x"}}},
		{"single multi part", Node{ID: "n", Msg: &schema.Message{Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeText, Text: "x"}}}},
			wire.Parts{wire.Text{Text: "x"}}},
		{"transport fields", Node{ID: "n", Msg: &schema.Message{Role: schema.Assistant, Content: "x", Name: "bot",
			ResponseMeta: &schema.ResponseMeta{FinishReason: "stop"},
			ToolCalls:    []schema.ToolCall{{ID: "c", Function: schema.FunctionCall{Name: "N"}}}}},
			wire.Parts{wire.Text{Text: "x"}, wire.ToolCall{CallID: "c", Name: "N"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRegistry(t)
			w, err := ToWire(r, c.in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(w.Parts, c.want) {
				t.Fatalf("parts = %#v, want %#v", w.Parts, c.want)
			}
			if _, err := FromWire(r, w); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnregisteredExtrasDroppedAndCounted(t *testing.T) {
	r := newRegistry(t)
	var reported []string
	r.OnWriteDrop(func(origin, key string) { reported = append(reported, origin+" "+key) })
	n := Node{ID: "a", Msg: &schema.Message{Role: schema.Assistant, Content: "x",
		Extra: map[string]any{OriginKey: "openai:c", "thought": thought{"s"}, "openai-request-id": "req-1", "other": 2},
		ToolCalls: []schema.ToolCall{{ID: "c", Function: schema.FunctionCall{Name: "N"},
			Extra: map[string]any{"tc": 1}}}}}
	w, err := ToWire(r, n)
	if err != nil {
		t.Fatal(err)
	}
	if r.Dropped() != 3 {
		t.Fatalf("Dropped = %d, want 3 (two message keys, one tool call key)", r.Dropped())
	}
	slices.Sort(reported)
	if want := []string{"openai:c openai-request-id", "openai:c other", "openai:c tc"}; !slices.Equal(reported, want) {
		t.Fatalf("reported %q, want %q", reported, want)
	}
	back, err := FromWire(r, w)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{OriginKey: "openai:c", "thought": thought{"s"}}
	if !reflect.DeepEqual(back.Msg.Extra, want) {
		t.Fatalf("Extra = %#v, want %#v", back.Msg.Extra, want)
	}

	// A key registered when written but not when read is dropped on read.
	later := wire.NewRegistry()
	back, err = FromWire(later, w)
	if err != nil {
		t.Fatal(err)
	}
	if later.Dropped() != 1 || !reflect.DeepEqual(back.Msg.Extra, map[string]any{OriginKey: "openai:c"}) {
		t.Fatalf("read with empty registry: Extra %#v dropped %d", back.Msg.Extra, later.Dropped())
	}
}

func TestStatusMapping(t *testing.T) {
	r := newRegistry(t)
	for _, s := range []wire.ToolStatus{wire.ToolOK, wire.ToolError, wire.ToolInterrupted, wire.ToolCancelled} {
		n, err := FromWire(r, wire.Node{ID: "t", Role: wire.RoleTool,
			Parts: wire.Parts{wire.ToolResult{CallID: "c", Status: s}}})
		if err != nil {
			t.Fatal(err)
		}
		wantStatus := s
		if s == wire.ToolOK || s == wire.ToolError {
			wantStatus = ""
		}
		if n.Meta.IsError != (s != wire.ToolOK) || n.Meta.Status != wantStatus {
			t.Errorf("status %s: IsError = %v, Status = %q", s, n.Meta.IsError, n.Meta.Status)
		}
	}
}

func TestStripForeign(t *testing.T) {
	m := &schema.Message{Role: schema.Assistant, Extra: map[string]any{OriginKey: "a", "k": 1}}
	if got := StripForeign(m, "a"); got != m {
		t.Error("same origin was copied")
	}
	got := StripForeign(m, "b")
	if got == m || got.Extra != nil || m.Extra["k"] != 1 {
		t.Errorf("foreign origin: got %#v, original %#v", got.Extra, m.Extra)
	}
	bare := &schema.Message{Role: schema.User}
	if StripForeign(bare, "b") != bare {
		t.Error("message without Extra was copied")
	}
}

func TestBlobKeyHelpers(t *testing.T) {
	shared := map[string]any{"keep": 1}
	in := schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL, Extra: shared}
	if k, ok := InputBlobKey(in); ok || k != "" {
		t.Fatalf("empty InputBlobKey = %q, %v", k, ok)
	}
	SetInputBlobKey(&in, "o/k")
	if _, mutated := shared[BlobKeyExtra]; mutated {
		t.Fatal("SetInputBlobKey mutated shared Extra map")
	}
	if k, ok := InputBlobKey(in); !ok || k != "o/k" || in.Extra["keep"] != 1 {
		t.Fatalf("InputBlobKey = %q, %v, extra=%v", k, ok, in.Extra)
	}
	inCopy := in
	ClearInputBlobKey(&inCopy)
	if k, ok := InputBlobKey(inCopy); ok || k != "" || inCopy.Extra["keep"] != 1 {
		t.Fatalf("after ClearInputBlobKey = %q, %v, extra=%v", k, ok, inCopy.Extra)
	}
	if k, ok := InputBlobKey(in); !ok || k != "o/k" {
		t.Fatalf("ClearInputBlobKey mutated original: %q, %v", k, ok)
	}

	only := schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL}
	SetInputBlobKey(&only, "o/only")
	ClearInputBlobKey(&only)
	if only.Extra != nil {
		t.Fatalf("ClearInputBlobKey left non-nil Extra: %#v", only.Extra)
	}

	out := schema.MessageOutputPart{Type: schema.ChatMessagePartTypeImageURL, Extra: shared}
	SetOutputBlobKey(&out, "o/out")
	if _, mutated := shared[BlobKeyExtra]; mutated {
		t.Fatal("SetOutputBlobKey mutated shared Extra map")
	}
	if k, ok := OutputBlobKey(out); !ok || k != "o/out" {
		t.Fatalf("OutputBlobKey = %q, %v", k, ok)
	}
	ClearOutputBlobKey(&out)
	if k, ok := OutputBlobKey(out); ok || k != "" || out.Extra["keep"] != 1 {
		t.Fatalf("after ClearOutputBlobKey = %q, %v, extra=%v", k, ok, out.Extra)
	}

	tp := ToolImagePart("o/tool", "image/png")
	if tp.Type != schema.ToolPartTypeImage || tp.Image == nil || tp.Image.URL != nil || tp.Image.MIMEType != "image/png" {
		t.Fatalf("ToolImagePart = %#v", tp)
	}
	if k, ok := ToolBlobKey(tp); !ok || k != "o/tool" {
		t.Fatalf("ToolBlobKey = %q, %v", k, ok)
	}
	if k, ok := ToolBlobKey(schema.ToolOutputPart{}); ok || k != "" {
		t.Fatalf("empty ToolBlobKey = %q, %v", k, ok)
	}
}

func TestToWireRejectsURLAndDualMedia(t *testing.T) {
	r := newRegistry(t)
	u := "https://example.com/a.png"
	b64 := "aGk="
	withKey := func(p schema.MessageInputPart) schema.MessageInputPart {
		SetInputBlobKey(&p, "o/k")
		return p
	}
	cases := []struct {
		name string
		n    Node
	}{
		{"input image URL", Node{ID: "n", Msg: &schema.Message{Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{URL: &u, MIMEType: "image/png"}}}}}}},
		{"input image URL and key", Node{ID: "n", Msg: &schema.Message{Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{withKey(schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{URL: &u, MIMEType: "image/png"}}})}}}},
		{"input image base64 and key", Node{ID: "n", Msg: &schema.Message{Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{withKey(schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &b64, MIMEType: "image/png"}}})}}}},
		{"input file URL", Node{ID: "n", Msg: &schema.Message{Role: schema.User,
			UserInputMultiContent: []schema.MessageInputPart{{Type: schema.ChatMessagePartTypeFileURL,
				File: &schema.MessageInputFile{MessagePartCommon: schema.MessagePartCommon{URL: &u, MIMEType: "application/pdf"}}}}}}},
		{"output image URL", Node{ID: "n", Msg: &schema.Message{Role: schema.Assistant,
			AssistantGenMultiContent: []schema.MessageOutputPart{{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageOutputImage{MessagePartCommon: schema.MessagePartCommon{URL: &u, MIMEType: "image/png"}}}}}}},
		{"output image base64", Node{ID: "n", Msg: &schema.Message{Role: schema.Assistant,
			AssistantGenMultiContent: []schema.MessageOutputPart{{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageOutputImage{MessagePartCommon: schema.MessagePartCommon{Base64Data: &b64, MIMEType: "image/png"}}}}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := ToWire(r, c.n); !errors.Is(err, ErrUnsupported) {
				t.Fatalf("ToWire = %v, want ErrUnsupported", err)
			}
		})
	}
}

func TestConversionErrorsAreValues(t *testing.T) {
	_, err := ToWire(newRegistry(t), Node{ID: "n"})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
}
