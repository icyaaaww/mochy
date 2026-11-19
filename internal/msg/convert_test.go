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

func TestBlobKey(t *testing.T) {
	cases := []struct {
		url, key string
		ok       bool
	}{{BlobURL("o/k"), "o/k", true}, {BlobScheme, "", false}, {"https://x/y", "", false}}
	for _, c := range cases {
		if k, ok := BlobKey(c.url); k != c.key || ok != c.ok {
			t.Errorf("BlobKey(%q) = %q, %v", c.url, k, ok)
		}
	}
}

func TestConversionErrorsAreValues(t *testing.T) {
	_, err := ToWire(newRegistry(t), Node{ID: "n"})
	if !errors.Is(err, ErrUnsupported) {
		t.Fatalf("err = %v", err)
	}
}
