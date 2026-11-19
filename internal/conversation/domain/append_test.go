package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func lease(b kernel.BranchID) *kernel.LeaseRef {
	return &kernel.LeaseRef{Key: kernel.WriterKey(b), Gen: 1}
}

func text(id, s string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleUser, Parts: wire.Parts{wire.Text{Text: s}}}
}

func call(id, callID string, run kernel.RunID) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleAssistant, Origin: wire.Origin{Run: run},
		Parts: wire.Parts{wire.ToolCall{CallID: callID, Name: "bash"}}}
}

func result(id, callID string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleTool,
		Parts: wire.Parts{wire.ToolResult{CallID: callID, Status: wire.ToolOK}}}
}

func mustAppend(t *testing.T, v WriteView, es ...wire.Entry) WriteView {
	t.Helper()
	next, _, _, err := v.Append(v.Head, lease(v.Branch), es, nil)
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	return next
}

func TestAppendRejects(t *testing.T) {
	_, root := NewRootLog("o", "t", "b")
	deleted := root
	deleted.Deleted = true
	open := mustAppend(t, root, call("n1", "c1", "r1"))
	other := &kernel.LeaseRef{Key: kernel.WriterKey("x"), Gen: 1}
	cases := []struct {
		name     string
		v        WriteView
		expected kernel.Seq
		lease    *kernel.LeaseRef
		entries  []wire.Entry
		want     error
	}{
		{"stale expected", root, 0, lease("b"), []wire.Entry{text("n1", "hi")}, ErrSeqConflict},
		{"ahead expected", root, 2, lease("b"), []wire.Entry{text("n1", "hi")}, ErrSeqConflict},
		{"deleted", deleted, 1, lease("b"), []wire.Entry{text("n1", "hi")}, ErrBranchDeleted},
		{"no lease", root, 1, nil, []wire.Entry{text("n1", "hi")}, ErrLeaseRequired},
		{"other branch lease", root, 1, other, []wire.Entry{text("n1", "hi")}, ErrLeaseMismatch},
		{"genesis again", root, 1, lease("b"), []wire.Entry{wire.Root{}}, ErrEntryMisplaced},
		{"orphan result", root, 1, lease("b"), []wire.Entry{result("n1", "c9")}, ErrToolResultOrphan},
		{"text while open", open, 2, lease("b"), []wire.Entry{text("n2", "hi")}, ErrToolCallOpen},
		{"two results in one node", open, 2, lease("b"),
			[]wire.Entry{wire.Node{ID: "n2", Role: wire.RoleTool, Parts: wire.Parts{
				wire.ToolResult{CallID: "c1"}, wire.ToolResult{CallID: "c1"}}}}, ErrToolNodeShape},
		{"wrong result while open", open, 2, lease("b"), []wire.Entry{result("n2", "c2")}, ErrToolResultOrphan},
		{"failure while open", open, 2, lease("b"), []wire.Entry{wire.Failure{Run: "r1"}}, ErrToolCallOpen},
		{"inline image", root, 1, lease("b"), []wire.Entry{wire.Node{ID: "n1", Role: wire.RoleUser,
			Parts: wire.Parts{wire.Image{Key: "data:image/png;base64,AA"}}}}, ErrInlineBlob},
		{"file without key", root, 1, lease("b"), []wire.Entry{wire.Node{ID: "n1", Role: wire.RoleUser,
			Parts: wire.Parts{wire.File{Name: "a.txt"}}}}, ErrInlineBlob},
	}
	for _, c := range cases {
		next, cs, facts, err := c.v.Append(c.expected, c.lease, c.entries, nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if cs != nil || facts != nil || next.Head != c.v.Head {
			t.Errorf("%s: rejected append changed state: head %d, %d committed", c.name, next.Head, len(cs))
		}
	}
}

func TestAppendToolCycle(t *testing.T) {
	_, v := NewRootLog("o", "t", "b")
	v = mustAppend(t, v, text("n1", "run ls"))
	next, cs, facts, err := v.Append(2, lease("b"), []wire.Entry{call("n2", "c1", "r1"), result("n3", "c1"),
		wire.Node{ID: "n4", Role: wire.RoleAssistant, Origin: wire.Origin{Run: "r1"},
			Parts: wire.Parts{wire.Text{Text: "done"}}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	closed := []bool{false, true, true}
	for i, c := range cs {
		if c.Ref != (NodeRef{Branch: "b", Seq: kernel.Seq(i + 3)}) || c.Closed != closed[i] {
			t.Errorf("committed %d = %+v, want seq %d closed %v", i, c.Ref, i+3, closed[i])
		}
	}
	if next.Head != 5 || next.Leaf != "n4" || next.LastClosed.Seq != 5 || next.OpenCalls != nil {
		t.Errorf("view = %+v", next)
	}
	if v.Head != 2 {
		t.Errorf("old view mutated: head %d", v.Head)
	}
	m, ok := facts[0].(wire.MessageCommitted)
	if !ok || m.From != 3 || m.To != 5 || len(m.Nodes) != 3 || m.Nodes[1].Visible || !m.Nodes[2].Visible {
		t.Errorf("fact = %+v", facts[0])
	}
}
