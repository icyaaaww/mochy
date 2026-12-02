package domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func raws(t *testing.T, es ...wire.Entry) []wire.RawEntry {
	t.Helper()
	out := make([]wire.RawEntry, len(es))
	for i, e := range es {
		r, err := wire.Encode(e)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = r
	}
	return out
}

func TestFoldPath(t *testing.T) {
	early := seg(ref("a", 2), "early")
	own := seg(ref("b", 2), "own")
	ancestorOnly := seg(ref("a", 2), "a only")
	a := raws(t, wire.Root{}, text("n1", "1"), text("n2", "2"), ancestorOnly)
	b := raws(t, wire.Forked{Parent: "a", At: ref("a", 3), Kind: wire.BranchUser},
		text("m1", "x"), early, own, call("m2", "c1", "r1"))
	s, err := FoldPath([]PrefixLog{{Prefix: PrefixRef{"a", 3}, Raw: a[:3]}, {Prefix: PrefixRef{"b", 5}, Raw: b}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []kernel.NodeID
	for _, n := range s.Entries {
		ids = append(ids, n.Entry.(wire.Node).ID)
	}
	if !reflect.DeepEqual(ids, []kernel.NodeID{"n1", "n2", "m1", "m2"}) {
		t.Errorf("nodes = %v", ids)
	}
	if s.Branch != "b" || s.Head != 5 || s.LastClosed != ref("b", 2) || len(s.OpenCalls) != 1 {
		t.Errorf("state = %+v", s)
	}
	// The branch's last segment is in effect; an ancestor's never is.
	if want := (wire.PathSegment{Ref: ref("b", 4), Segment: own}); s.Segment == nil || *s.Segment != want {
		t.Errorf("segment = %+v, want %+v", s.Segment, want)
	}

	if _, err := FoldPath([]PrefixLog{{Prefix: PrefixRef{"a", 4}, Raw: a[:3]}}); !errors.Is(err, wire.ErrMalformedEntry) {
		t.Errorf("short prefix: %v", err)
	}
	if _, err := FoldPath([]PrefixLog{{Prefix: PrefixRef{"a", 1}, Raw: raws(t, text("n1", "1"))}}); !errors.Is(err, wire.ErrMalformedEntry) {
		t.Errorf("no genesis: %v", err)
	}
	future := []wire.RawEntry{{Type: wire.EntryType{Kind: wire.KindRoot, Version: 99}, Body: []byte("{}")}}
	if _, err := FoldPath([]PrefixLog{{Prefix: PrefixRef{"a", 1}, Raw: future}}); !errors.Is(err, ErrUnknownEntryVersion) {
		t.Errorf("future version: %v", err)
	}
}

func TestCloseDanglingAndOpen(t *testing.T) {
	open := []wire.OpenCall{{CallID: "c1", Name: "ask", Run: "parked"}, {CallID: "c2", Name: "bash", Run: "dead"}}
	ns := CloseDangling(open, "parked", "x1")
	if len(ns) != 1 || ns[0].ID != "x1" || len(ns[0].Parts) != 1 || ns[0].Parts[0].(wire.ToolResult).CallID != "c2" ||
		ns[0].Parts[0].(wire.ToolResult).Status != wire.ToolInterrupted || ns[0].Origin.Run != "parked" {
		t.Errorf("dangling = %+v", ns)
	}
	ns = CloseOpen(open, wire.ToolCancelled, "parked", "x2")
	if len(ns) != 2 || ns[0].ID != "x2-1" || ns[1].ID != "x2" ||
		ns[1].Parts[0].(wire.ToolResult).CallID != "c2" || ns[1].Parts[0].(wire.ToolResult).Status != wire.ToolCancelled {
		t.Errorf("close open = %+v", ns)
	}
	// The closing node is accepted by Append and leaves the path closed.
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, call("n1", "c1", "dead"))
	ns = CloseDangling(v.OpenCalls, "r2", "n2")
	v = mustAppend(t, v, ns[0], text("n3", "go on"), wire.Failure{Run: "r2", OnNode: "n3"})
	if v.OpenCalls != nil || v.Head != 5 {
		t.Errorf("after close = %+v", v)
	}
}
