package domain

import (
	"errors"
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func inj(id string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleInjection, Parts: wire.Parts{wire.Text{Text: "<system-reminder>"}}}
}

// Conversation row 18: under middle, the old assistant tail and a new user
// direction each get Total 1 and both start a branch.
func TestCrossRoleChildrenEachTotalOne(t *testing.T) {
	f := newTreeFixture(t)
	middle := f.add("main", text("middle", "q"))
	f.add("main", asst("old", "a"))
	f.branch("dir", "main", middle, wire.BranchUser)
	f.add("dir", text("new", "again"))
	rows := f.treeRows()
	for _, id := range []kernel.NodeID{"old", "new"} {
		if r := rows[id]; total(r) != 1 || !r.StartsBranch || r.ParentNo != f.nos["middle"] {
			t.Errorf("%s: parent %d starts %v siblings %+v", id, r.ParentNo, r.StartsBranch, r.Siblings)
		}
	}
}

// Conversation row 45: 1 user, 2 hidden, {3 assistant, 4 user fork}: three
// rows, 3 and 4 hang on 1.
func TestHiddenNodeChildrenHangOnVisibleAncestor(t *testing.T) {
	f := newTreeFixture(t)
	f.add("main", text("u1", "q"))
	hidden := f.add("main", inj("h2"))
	f.add("main", asst("a3", "a"))
	f.branch("fork", "main", hidden, wire.BranchUser)
	f.add("fork", text("u4", "edit"))
	rows := f.treeRows()
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for _, id := range []kernel.NodeID{"a3", "u4"} {
		if r := rows[id]; r.ParentNo != f.nos["u1"] || !r.StartsBranch {
			t.Errorf("%s: parent %d starts %v", id, r.ParentNo, r.StartsBranch)
		}
	}
}

// A deleted branch's nodes stay while a live path reads them, shown on
// that path's branch; what only the deleted branch read is gone.
func TestDeletedBranchKeepsWhatLivePathsRead(t *testing.T) {
	f := newTreeFixture(t)
	u1 := f.add("main", text("u1", "q"))
	f.add("main", asst("a1", "a"))
	f.branch("b", "main", u1, wire.BranchUser)
	a2 := f.add("b", asst("a2", "b"))
	f.add("b", text("only-b", "x"))
	f.branch("c", "b", a2, wire.BranchUser)
	f.add("c", text("u3", "y"))
	f.del("b")
	rows := f.treeRows()
	if _, ok := rows["only-b"]; ok {
		t.Error("a node only the deleted branch read is shown")
	}
	if r := rows["a2"]; r.Branch != "c" || total(r) != 2 {
		t.Errorf("a2: branch %s siblings %+v", r.Branch, r.Siblings)
	}
}

func ids(rows []Row) []kernel.NodeID {
	var out []kernel.NodeID
	for _, r := range rows {
		out = append(out, r.Node.ID)
	}
	return out
}

// A branch's history is its whole visible path with the tree's options;
// context_start is the first row after the branch's own last segment
// (old ContextStart), none for a fork, which takes no segment of its
// parent.
func TestBranchHistory(t *testing.T) {
	f := newTreeFixture(t)
	u1 := f.add("main", text("u1", "q"))
	f.put("main", wire.Segment{UpTo: u1, Summary: "early"}, 0)
	a1 := f.add("main", asst("a1", "a"))
	f.put("main", wire.Segment{UpTo: a1, Summary: "s"}, 0)
	u2 := f.add("main", text("u2", "q2"))
	f.add("main", asst("a2", "a2"))
	f.branch("retry", "main", u2, wire.BranchUser)
	f.add("retry", asst("a3", "a3"))
	m := NewTreeMap("t", f.rows)
	h, err := BranchHistory(m, f.logs, f.idx, "retry")
	if err != nil {
		t.Fatal(err)
	}
	if want := []kernel.NodeID{"u1", "a1", "u2", "a3"}; !reflect.DeepEqual(ids(h.Rows), want) {
		t.Errorf("rows = %v, want %v", ids(h.Rows), want)
	}
	if h.ContextStart != 0 || total(h.Rows[3]) != 2 {
		t.Errorf("context start %d, a3 siblings %+v", h.ContextStart, h.Rows[3].Siblings)
	}
	for _, r := range h.Rows {
		if r.At.IsZero() || r.No == 0 {
			t.Errorf("%s: at %v no %d", r.Node.ID, r.At, r.No)
		}
	}
	if h, _ := BranchHistory(m, f.logs, f.idx, "main"); h.ContextStart != f.nos["u2"] || len(h.Rows) != 4 {
		t.Errorf("main: start %d rows %v", h.ContextStart, ids(h.Rows))
	}
	f2 := newTreeFixture(t)
	f2.add("main", text("u1", "q"))
	if h, _ := BranchHistory(NewTreeMap("t", f2.rows), f2.logs, f2.idx, "main"); h.ContextStart != 0 {
		t.Errorf("no segment: start %d", h.ContextStart)
	}
	if _, err := BranchHistory(m, f.logs, f.idx, "zz"); !errors.Is(err, ErrBranchDeleted) {
		t.Errorf("missing branch: %v", err)
	}
}
