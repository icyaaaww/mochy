package wire

import (
	"github.com/mochyai/mochy/internal/kernel"
	"reflect"
	"testing"
)

func TestPathViewApply(t *testing.T) {
	call := Node{ID: "a", Role: RoleAssistant, Origin: Origin{Run: "r"},
		Parts: Parts{ToolCall{CallID: "c1", Name: "Read", Args: "{}"}, ToolCall{CallID: "c2", Name: "Grep", Args: "{}"}}}
	res1 := Node{ID: "t1", Role: RoleTool, Parts: Parts{ToolResult{CallID: "c1", Status: ToolOK}}}
	res2 := Node{ID: "t2", Role: RoleTool, Parts: Parts{ToolResult{CallID: "c2", Status: ToolError}}}
	seg := Segment{UpTo: NodeRef{"b", 1}, Summary: "s"}
	ref := func(s int64) NodeRef { return NodeRef{"b", kernel.Seq(s)} }

	v := PathView{Branch: "b", Head: 1, LastClosed: ref(1)}
	v = v.Apply(Committed{Ref: ref(2), Entry: call})
	if len(v.OpenCalls) != 2 || v.OpenCalls[0].Run != "r" || v.OpenCalls[1].At != ref(2) || v.LastClosed != ref(1) {
		t.Fatalf("after call: %+v", v)
	}
	v = v.Apply(Committed{Ref: ref(3), Entry: res1})
	if len(v.OpenCalls) != 1 || v.OpenCalls[0].CallID != "c2" {
		t.Fatalf("after first result: %+v", v.OpenCalls)
	}
	v = v.Apply(Committed{Ref: ref(4), Entry: res2, Closed: true})
	v = v.Apply(Committed{Ref: ref(5), Entry: seg, Closed: true})
	v = v.Apply(Committed{Ref: ref(6), Entry: Failure{Run: "r"}, Closed: true})

	want := PathView{Branch: "b", Head: 6, LastClosed: ref(6),
		Nodes:   []PathNode{{Ref: ref(2), Node: call}, {Ref: ref(3), Node: res1}, {Ref: ref(4), Node: res2}},
		Segment: &PathSegment{ref(5), seg}}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("view = %+v\nwant %+v", v, want)
	}
}

func TestPathViewApplyDoesNotAlias(t *testing.T) {
	base := PathView{Branch: "b", OpenCalls: make([]OpenCall, 0, 4)}
	call := Node{ID: "a", Parts: Parts{ToolCall{CallID: "c1", Name: "X"}, ToolCall{CallID: "c2", Name: "X"}}}
	v := base.Apply(Committed{Ref: NodeRef{"b", 1}, Entry: call})
	closed := v.Apply(Committed{Ref: NodeRef{"b", 2}, Entry: Node{Parts: Parts{ToolResult{CallID: "c1"}}}})
	if len(v.OpenCalls) != 2 || v.OpenCalls[0].CallID != "c1" {
		t.Fatalf("settling a later view changed an earlier one: %+v", v.OpenCalls)
	}
	if len(closed.OpenCalls) != 1 || closed.OpenCalls[0].CallID != "c2" {
		t.Fatalf("closed = %+v", closed.OpenCalls)
	}
}
