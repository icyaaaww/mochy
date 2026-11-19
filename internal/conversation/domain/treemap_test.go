package domain

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func row(b, parent kernel.BranchID, at NodeRef, kind BranchKind, head kernel.Seq, deleted bool) MapRow {
	return MapRow{BranchRow: BranchRow{Tree: "t", Branch: b, Parent: parent, ForkAt: at, Kind: kind},
		Head: head, Deleted: deleted}
}

// a is the root; b forks a at 3; c forks b at a:2 (an ancestor node);
// d is a delegate of b.
func sampleMap(deleted ...kernel.BranchID) TreeMap {
	del := map[kernel.BranchID]bool{}
	for _, d := range deleted {
		del[d] = true
	}
	u, dg := wire.BranchUser, wire.BranchDelegate
	return NewTreeMap("t", []MapRow{
		row("a", "", NodeRef{}, u, 5, del["a"]),
		row("b", "a", ref("a", 3), u, 4, del["b"]),
		row("c", "b", ref("a", 2), u, 2, del["c"]),
		row("d", "b", ref("b", 4), dg, 3, del["d"]),
	})
}

func TestTreeMapPathAndLeaves(t *testing.T) {
	m := sampleMap()
	p, err := m.Path("d")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Path{{"a", 3}, {"b", 4}, {"d", 3}}); !reflect.DeepEqual(p, want) {
		t.Errorf("path d = %v, want %v", p, want)
	}
	if p, _ := m.Path("c"); !reflect.DeepEqual(p, Path{{"a", 2}, {"c", 2}}) {
		t.Errorf("path c = %v", p)
	}
	if _, err := m.Path("zz"); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("missing path: %v", err)
	}
}

func grownRow(b, parent kernel.BranchID, at NodeRef, leaf kernel.Seq, at2 time.Time) MapRow {
	r := row(b, parent, at, wire.BranchUser, max(leaf, 1), false)
	r.LeafSeq, r.LeafAt, r.CreatedAt = leaf, at2, at2
	return r
}

// Port of TestBranchEntriesAreLeaves: main (u1 a1 u2 a2), edit forked at
// a1 with u2', retry forked at u2 with a2'; all three are leaves. A branch
// grown from main's tail hides main; an empty idle one does not.
func TestTreeMapLeavesFollowTheLeafRule(t *testing.T) {
	t1 := time.Unix(100, 0)
	base := []MapRow{
		grownRow("main", "", NodeRef{}, 5, t1),
		grownRow("edit", "main", ref("main", 3), 2, t1),
		grownRow("retry", "main", ref("main", 4), 2, t1),
	}
	cases := []struct {
		name  string
		extra []MapRow
		want  []kernel.BranchID
	}{
		{"three leaves", nil, []kernel.BranchID{"edit", "main", "retry"}},
		{"grown from main's tail", []MapRow{grownRow("grown", "main", ref("main", 5), 2, t1)},
			[]kernel.BranchID{"edit", "grown", "retry"}},
		{"idle empty on main's tail", []MapRow{grownRow("idle", "main", ref("main", 5), 0, t1)},
			[]kernel.BranchID{"edit", "idle", "main", "retry"}},
		{"delegate on main's tail", []MapRow{row("d", "main", ref("main", 5), wire.BranchDelegate, 3, false)},
			[]kernel.BranchID{"edit", "main", "retry"}},
	}
	for _, c := range cases {
		m := NewTreeMap("t", append(append([]MapRow(nil), base...), c.extra...))
		if got := m.Leaves(); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: leaves = %v, want %v", c.name, got, c.want)
		}
	}
}

// Port of TestBranchLeafOpensTheNewestEntryBelow (conversation row 46):
// older and newer grow from main's tail, newer off older's tail; beside
// forks main's question later. leaf(main) is newer.
func TestResolveLeaf(t *testing.T) {
	t1, t2, t3, t4 := time.Unix(100, 0), time.Unix(200, 0), time.Unix(300, 0), time.Unix(400, 0)
	m := NewTreeMap("t", []MapRow{
		grownRow("main", "", NodeRef{}, 3, t1),
		grownRow("older", "main", ref("main", 3), 3, t2),
		grownRow("newer", "older", ref("older", 3), 2, t3),
		grownRow("beside", "main", ref("main", 2), 2, t4),
		grownRow("idle", "main", ref("main", 3), 0, t4),
		{BranchRow: BranchRow{Tree: "t", Branch: "gone", Parent: "main", ForkAt: ref("main", 3), Kind: wire.BranchUser},
			Head: 2, LeafSeq: 2, LeafAt: t4, Deleted: true},
	})
	none := func(kernel.BranchID) bool { return false }
	cases := []struct {
		b       kernel.BranchID
		running func(kernel.BranchID) bool
		want    kernel.BranchID
		err     error
	}{
		{"main", none, "newer", nil},
		{"older", none, "newer", nil},
		{"newer", none, "newer", nil},
		{"beside", none, "beside", nil},
		{"main", func(b kernel.BranchID) bool { return b == "main" }, "main", nil},
		{"main", func(b kernel.BranchID) bool { return b == "idle" }, "idle", nil},
		{"t", none, "", ErrBranchNotFound},
		{"gone", none, "", ErrBranchNotFound},
	}
	for _, c := range cases {
		got, err := m.ResolveLeaf(c.b, c.running)
		if !errors.Is(err, c.err) || got != c.want {
			t.Errorf("leaf(%s) = %q, %v; want %q, %v", c.b, got, err, c.want, c.err)
		}
	}
}

// TestTreeMapNewest: a branch with a node of its own beats one without,
// then the newer leaf write, then the larger id; deleted branches never
// win.
func TestTreeMapNewest(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	own := func(r MapRow, seq kernel.Seq, at time.Duration) MapRow {
		r.LeafSeq, r.LeafAt = seq, t0.Add(at)
		return r
	}
	u := wire.BranchUser
	for _, c := range []struct {
		name string
		rows []MapRow
		want kernel.BranchID
		ok   bool
	}{
		{"none written, larger id", []MapRow{row("a", "", NodeRef{}, u, 1, false), row("b", "a", ref("a", 1), u, 1, false)}, "b", true},
		{"own node beats a newer id", []MapRow{own(row("a", "", NodeRef{}, u, 2, false), 2, 0), row("b", "a", ref("a", 1), u, 1, false)}, "a", true},
		{"newer leaf write", []MapRow{own(row("a", "", NodeRef{}, u, 3, false), 3, time.Second), own(row("b", "a", ref("a", 1), u, 2, false), 2, 0)}, "a", true},
		{"same time, larger id", []MapRow{own(row("a", "", NodeRef{}, u, 2, false), 2, 0), own(row("b", "a", ref("a", 1), u, 2, false), 2, 0)}, "b", true},
		{"deleted newest skipped", []MapRow{own(row("a", "", NodeRef{}, u, 2, false), 2, 0), own(row("b", "a", ref("a", 1), u, 2, true), 2, time.Hour)}, "a", true},
		{"all deleted", []MapRow{row("a", "", NodeRef{}, u, 1, true)}, "", false},
	} {
		b, ok := NewTreeMap("t", c.rows).Newest()
		if b != c.want || ok != c.ok {
			t.Errorf("%s: Newest = %q, %v; want %q, %v", c.name, b, ok, c.want, c.ok)
		}
	}
}
