package app

import (
	"testing"

	"github.com/mochyai/mochy/internal/msg/wire"
)

func TestTreeOfFillsResultNamesFromOpenCalls(t *testing.T) {
	tr := Tree{ID: "tree_a", Sessions: []Session{{ID: "session_a", CreatedAt: at(0)}, {ID: "session_b", CreatedAt: at(1)}}}
	ms := []Message{
		msgRow(1, "session_a", 0, "user", text("user", "work")),
		msgRow(2, "session_a", 1, "assistant", map[string]any{"role": "assistant", "tool_calls": []any{
			map[string]any{"id": "a", "type": "function", "function": map[string]any{"name": "Agent", "arguments": "{}"}},
			map[string]any{"id": "b", "type": "function", "function": map[string]any{"name": "Read", "arguments": "{}"}},
		}}),
		msgRow(3, "session_a", 2, "tool", map[string]any{"role": "tool", "tool_call_id": "b", "content": "read"}),
		msgRow(4, "session_a", 3, "tool", map[string]any{"role": "tool", "tool_call_id": "a", "content": "agent"}),
		msgRow(5, "session_b", 2, "tool", map[string]any{"role": "tool", "tool_call_id": "a", "content": "fork agent"}),
		msgRow(6, "session_b", 5, "tool", map[string]any{"role": "tool", "tool_call_id": "b", "tool_name": "Read", "content": "fork read"}),
	}
	got, err := convert(t, newV0(), nil, newSink()).treeOf(t.Context(), tr, ms)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]wire.ToolResult{
		3: {CallID: "b", Name: "Read", Content: "read", Status: wire.ToolOK},
		4: {CallID: "a", Name: "Agent", Content: "agent", Status: wire.ToolOK},
		5: {CallID: "a", Name: "Agent", Content: "fork agent", Status: wire.ToolOK},
		6: {CallID: "b", Name: "Read", Content: "fork read", Status: wire.ToolOK},
	}
	seen := 0
	for _, b := range got.Branches {
		for _, e := range b.Entries {
			if w, ok := want[e.No]; ok {
				seen++
				r := e.Node.Parts[0].(wire.ToolResult)
				if r.CallID != w.CallID || r.Name != w.Name || r.Content != w.Content || r.Status != w.Status {
					t.Errorf("message %d result %+v, want %+v", e.No, r, w)
				}
			}
		}
	}
	if seen != len(want) {
		t.Fatalf("saw %d results, want %d", seen, len(want))
	}
}
