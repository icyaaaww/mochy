package domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func ref(b kernel.BranchID, s kernel.Seq) NodeRef { return NodeRef{Branch: b, Seq: s} }

func seg(upTo NodeRef, sum string) wire.Segment {
	return wire.Segment{UpTo: upTo, Summary: sum}
}

func TestForkPoint(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, text("n1", "q"), call("n2", "c1", "r1"))
	open := ForkSite{At: ref("a", 3), No: 2, Open: v.OpenCalls, LastClosed: ref("a", 2)}
	cases := []struct {
		name string
		site ForkSite
		kind BranchKind
		want error
	}{
		{"user at closed node", ClosedSite(ref("a", 2), 1), wire.BranchUser, nil},
		{"user at open node", open, wire.BranchUser, nil},
		{"user at genesis", GenesisSite("a"), wire.BranchUser, nil},
		{"off path", ClosedSite(ref("z", 2), 1), wire.BranchUser, ErrForkPointInvalid},
		{"beyond head", ClosedSite(ref("a", 9), 1), wire.BranchUser, ErrForkPointInvalid},
		{"delegate at last closed", ClosedSite(ref("a", 2), 1), wire.BranchDelegate, nil},
		{"delegate elsewhere", open, wire.BranchDelegate, ErrForkPointInvalid},
		{"delegate at genesis of a closed parent", GenesisSite("a"), wire.BranchDelegate, ErrForkPointInvalid},
	}
	for _, c := range cases {
		_, _, fact, err := Fork(v, c.site, c.kind, "b", "r2")
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if err == nil && (fact.AtNo != c.site.No || fact.At != c.site.Numbered) {
			t.Errorf("%s: fact at %v No %d, want %v No %d", c.name, fact.At, fact.AtNo, c.site.Numbered, c.site.No)
		}
	}

	// A delegate fork of a parent closed nowhere past its genesis fails with
	// ErrNoClosedForkPoint, whether LastClosed is zero or the root genesis.
	_, emptyRoot := NewRootLog("o", "t", "r")
	if _, _, _, err := Fork(emptyRoot, ForkSite{}, wire.BranchDelegate, "d1", "r2"); !errors.Is(err, ErrNoClosedForkPoint) {
		t.Errorf("delegate of empty root: err = %v, want %v", err, ErrNoClosedForkPoint)
	}
	_, emptyChild, _, err := Fork(v, GenesisSite("a"), wire.BranchUser, "c", "r1")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := Fork(emptyChild, GenesisSite("a"), wire.BranchDelegate, "d2", "r2"); !errors.Is(err, ErrNoClosedForkPoint) {
		t.Errorf("delegate of empty genesis child: err = %v, want %v", err, ErrNoClosedForkPoint)
	}
}

// A fork at an open point keeps the call open on the child, so the next
// node must settle it (code:conversation#64 drops ErrForkPointOpen).
func TestForkAtOpenPointKeepsCallsOpen(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, text("n1", "q"), call("n2", "c1", "r1"))
	site := ForkSite{At: ref("a", 3), No: 2, Open: v.OpenCalls, LastClosed: ref("a", 2)}
	_, child, _, err := Fork(v, site, wire.BranchUser, "b", "r2")
	if err != nil {
		t.Fatal(err)
	}
	if len(child.OpenCalls) != 1 || child.LastClosed != ref("a", 2) {
		t.Fatalf("child view = %+v", child)
	}
	if _, _, _, err := child.Append(1, lease("b"), []wire.Entry{text("m1", "x")}, nil); !errors.Is(err, ErrToolCallOpen) {
		t.Errorf("text over an open call: %v, want %v", err, ErrToolCallOpen)
	}
	if _, _, _, err := child.Append(1, lease("b"), []wire.Entry{result("m1", "c1")}, nil); err != nil {
		t.Errorf("settling the call: %v", err)
	}
}

// A fork at the genesis starts a sibling of the root's first node: its
// path is the root genesis and its own log.
func TestForkAtGenesis(t *testing.T) {
	_, v := NewRootLog("o", "t", "a")
	v = mustAppend(t, v, text("n1", "first"))
	g, child, fact, err := Fork(v, GenesisSite("a"), wire.BranchUser, "b", "r2")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Path{{"a", 1}, {"b", 1}}); !reflect.DeepEqual(child.Path, want) {
		t.Errorf("path = %v, want %v", child.Path, want)
	}
	if g.(wire.Forked).At != ref("a", 1) || fact.AtNo != 0 || child.LastClosed != ref("a", 1) {
		t.Errorf("genesis %+v fact %+v view %+v", g, fact, child)
	}
}

// Old TestCompactionBranchKeepsOwnPath: a fork takes none of its
// parent's segments, before or after its fork point; the child compacts
// its own path.
func TestForkKeepsNoSegment(t *testing.T) {
	_, a := NewRootLog("o", "t", "a")
	a = mustAppend(t, a, text("n1", "1"), text("n2", "2"), text("n3", "3"), text("n4", "4"), text("n5", "5"))
	pts := []PathPoint{{ref("a", 3), true}}
	a, _, _, err := a.Append(a.Head, lease("a"), []wire.Entry{seg(ref("a", 3), "parent"), text("n6", "6")}, pts)
	if err != nil {
		t.Fatal(err)
	}
	genesis, b, fact, err := Fork(a, ClosedSite(ref("a", 4), 4), wire.BranchUser, "b", "r1")
	if err != nil {
		t.Fatal(err)
	}
	if want := (wire.Forked{Parent: "a", At: ref("a", 4), Kind: wire.BranchUser, Run: "r1"}); genesis != want {
		t.Errorf("genesis = %+v", genesis)
	}
	if want := (Path{{"a", 4}, {"b", 1}}); !reflect.DeepEqual(b.Path, want) || b.Segment != nil {
		t.Errorf("path = %v segment %+v", b.Path, b.Segment)
	}
	if fact.Parent != "a" || fact.At != ref("a", 4) || fact.Origin != wire.ForkUser || b.LastClosed != ref("a", 4) {
		t.Errorf("fact = %+v view = %+v", fact, b)
	}
	// The child's own segment may end on the shared prefix.
	b = mustAppend(t, b, text("m1", "b1"))
	b, _, _, err = b.Append(b.Head, lease("b"), []wire.Entry{seg(ref("a", 3), "child")}, pts)
	if err != nil || b.Segment == nil || b.Segment.Segment.Summary != "child" {
		t.Fatalf("child segment %+v, %v", b.Segment, err)
	}
}

// A segment ends at a resolved closed node on the path, before the head and
// past the segment in effect: the branch's last segment is the one
// reaching furthest.
func TestSegmentRules(t *testing.T) {
	_, a := NewRootLog("o", "t", "a")
	a = mustAppend(t, a, text("n1", "1"), text("n2", "2"), call("n3", "c1", "r"), result("n4", "c1"), text("n5", "5"))
	pts := []PathPoint{{ref("a", 2), true}, {ref("a", 3), true}, {ref("a", 4), false},
		{ref("a", 5), true}, {ref("a", 6), true}}
	base, _, _, err := a.Append(a.Head, lease("a"), []wire.Entry{seg(ref("a", 3), "s")}, pts)
	if err != nil || base.Segment == nil || base.Segment.Ref != ref("a", 7) {
		t.Fatalf("base segment %+v, %v", base.Segment, err)
	}
	cases := []struct {
		name string
		s    wire.Segment
		pts  []PathPoint
		want error
	}{
		{"at an open point", seg(ref("a", 4), "x"), pts, ErrSegmentRange},
		{"unresolved", seg(ref("a", 5), "x"), nil, ErrSegmentRange},
		{"off path", seg(ref("z", 2), "x"), pts, ErrSegmentRange},
		{"not past the one in effect", seg(ref("a", 3), "x"), pts, ErrSegmentRange},
		{"before the one in effect", seg(ref("a", 2), "x"), pts, ErrSegmentRange},
		{"further", seg(ref("a", 5), "x"), pts, nil},
	}
	head := mustAppend(t, base, text("n7", "7"))
	_, _, _, err = head.Append(head.Head, lease("a"), []wire.Entry{text("n8", "8"), seg(ref("a", 10), "x")}, pts)
	if !errors.Is(err, ErrSegmentRange) {
		t.Errorf("at head: err = %v, want %v", err, ErrSegmentRange)
	}
	for _, c := range cases {
		v := head
		next, _, facts, err := v.Append(v.Head, lease("a"), []wire.Entry{c.s}, c.pts)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if err == nil {
			f, ok := facts[0].(wire.SegmentCommitted)
			if !ok || len(facts) != 1 || f.UpTo != c.s.UpTo || next.Segment.Segment != c.s {
				t.Errorf("%s: facts = %+v, segment %+v", c.name, facts, next.Segment)
			}
		}
	}
}
