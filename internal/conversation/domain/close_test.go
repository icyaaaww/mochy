package domain

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// TestCloseOpenThreeCalls: a run ending with three open calls gets one
// tool node per call, in call order, the last one with the given id, and
// Append takes them with the Failure after.
func TestCloseOpenThreeCalls(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, wire.Node{ID: "a1", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r"},
		Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "Read"}, wire.ToolCall{CallID: "c2", Name: "Grep"},
			wire.ToolCall{CallID: "c3", Name: "Bash"}}})
	ns := CloseOpen(v.OpenCalls, wire.ToolCancelled, "r", "end-r")
	var ids []kernel.NodeID
	var es []wire.Entry
	for i, n := range ns {
		ids = append(ids, n.ID)
		want := wire.Parts{wire.ToolResult{CallID: v.OpenCalls[i].CallID, Name: v.OpenCalls[i].Name, Status: wire.ToolCancelled}}
		if n.Role != wire.RoleTool || n.Origin.Run != "r" || !reflect.DeepEqual(n.Parts, want) {
			t.Errorf("node %d = %+v, want parts %+v", i, n, want)
		}
		es = append(es, n)
	}
	if !reflect.DeepEqual(ids, []kernel.NodeID{"end-r-1", "end-r-2", "end-r"}) {
		t.Fatalf("ids = %v", ids)
	}
	es = append(es, wire.Failure{Run: "r", OnNode: "end-r"})
	v = mustAppend(t, v, es...)
	if v.OpenCalls != nil || v.Head != 6 || v.Leaf != "end-r" {
		t.Errorf("after close: open %v head %d leaf %s", v.OpenCalls, v.Head, v.Leaf)
	}
}

func TestCloseNothingOpen(t *testing.T) {
	if ns := CloseOpen(nil, wire.ToolInterrupted, "r", "end-r"); ns != nil {
		t.Errorf("CloseOpen(nil) = %+v", ns)
	}
	open := []wire.OpenCall{{CallID: "c1", Name: "ask", Run: "parked"}}
	if ns := CloseDangling(open, "parked", "x"); ns != nil {
		t.Errorf("closed the current run's own call: %+v", ns)
	}
}

// TestResultNodeShape: a result node holds one result first, then what the
// tool returned besides its text; it may settle a call while others of the
// same turn are still open.
func TestResultNodeShape(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, wire.Node{ID: "a1", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r"},
		Parts: wire.Parts{wire.ToolCall{CallID: "c1", Name: "Read"}, wire.ToolCall{CallID: "c2", Name: "Read"}}})
	shot := wire.Node{ID: "t1", Role: wire.RoleTool, Parts: wire.Parts{wire.ToolResult{CallID: "c1", Status: wire.ToolOK},
		wire.Image{Key: "o/shot", Mime: "image/png"}, wire.Text{Text: "caption"}}}
	v = mustAppend(t, v, shot)
	if len(v.OpenCalls) != 1 || v.OpenCalls[0].CallID != "c2" {
		t.Fatalf("open after first result = %+v", v.OpenCalls)
	}
	bad := []struct {
		name string
		n    wire.Node
	}{
		{"two results", wire.Node{ID: "t2", Role: wire.RoleTool, Parts: wire.Parts{
			wire.ToolResult{CallID: "c2"}, wire.ToolResult{CallID: "c2"}}}},
		{"result after text", wire.Node{ID: "t2", Role: wire.RoleTool, Parts: wire.Parts{
			wire.Text{Text: "x"}, wire.ToolResult{CallID: "c2"}}}},
		{"result on a user node", wire.Node{ID: "t2", Role: wire.RoleUser, Parts: wire.Parts{wire.ToolResult{CallID: "c2"}}}},
		{"tool node without result", wire.Node{ID: "t2", Role: wire.RoleTool, Parts: wire.Parts{wire.Text{Text: "x"}}}},
	}
	for _, c := range bad {
		if _, _, _, err := v.Append(v.Head, lease(v.Branch), []wire.Entry{c.n}, nil); err == nil {
			t.Errorf("%s: accepted", c.name)
		}
	}
}
