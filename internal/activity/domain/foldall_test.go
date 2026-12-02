package domain

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// A writer hands over every change of its transaction at once: folding
// them in one FoldAll leaves the same rows as folding them one by one.
func TestFoldAllEqualsOneByOne(t *testing.T) {
	msg := func(b kernel.BranchID, head kernel.Seq, no int64, text string) Fact {
		return MessageCommitted{Branch: b, Head: head, At: t0.Add(time.Duration(no) * time.Second),
			Nodes: []wire.CommittedNode{{No: no, Role: "user", Visible: true, Preview: text, Turn: true}}}
	}
	fork := func(b, parent kernel.BranchID, at kernel.Seq, atNo int64) Fact {
		f := BranchForked{Branch: b, Owner: "alice", Tree: "t", Parent: parent, AtNo: atNo, Origin: OriginUser, At: t0}
		if parent != "" {
			f.ForkAt = wire.NodeRef{Branch: parent, Seq: at}
		}
		return f
	}
	for _, c := range []struct {
		name  string
		facts []Fact
	}{
		{"admission: fork, start, inbox", []Fact{fork("a", "", 0, 0), RunStarted{Branch: "a", Run: "r1"},
			InboxSettled{Branch: "a", Item: "i1", Run: "r1"}, msg("a", 1, 1, "hi")}},
		{"fork off a tail then delete it", []Fact{fork("a", "", 0, 0), msg("a", 1, 1, "one"),
			fork("b", "a", 1, 1), msg("b", 2, 2, "two"), BranchDeleted{Branch: "a"}}},
		{"delete then the tree", []Fact{fork("a", "", 0, 0), msg("a", 1, 1, "x"), BranchDeleted{Branch: "a"},
			TreeDeleted{Tree: "t", Owner: "alice"}}},
		{"run ends, title, pin", []Fact{fork("a", "", 0, 0), RunStarted{Branch: "a", Run: "r1"},
			msg("a", 1, 1, "q"), RunEnded{Branch: "a", Run: "r1", Outcome: OutcomeCompleted},
			TitleSet{Branch: "a", Title: "T"}, PinSet{Branch: "a", Pinned: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			one := map[kernel.BranchID]Entry{}
			for _, f := range c.facts {
				applyChanges(one, Fold(slices.Collect(maps.Values(one)), f))
			}
			all := map[kernel.BranchID]Entry{}
			applyChanges(all, FoldAll(nil, c.facts))
			if !reflect.DeepEqual(one, all) {
				t.Fatalf("one by one %+v\nall at once %+v", one, all)
			}
		})
	}
}

func applyChanges(rows map[kernel.BranchID]Entry, cs []Change) {
	for _, c := range cs {
		if c.Removed {
			delete(rows, c.Entry.Branch)
		} else {
			rows[c.Entry.Branch] = c.Entry
		}
	}
}

func TestDiff(t *testing.T) {
	for _, c := range []struct {
		name             string
		seen             map[kernel.TreeID]kernel.Seq
		now              []TreeStamp
		changed, removed []kernel.TreeID
	}{
		{"nothing seen, nothing stored", nil, nil, nil, nil},
		{"same versions", map[kernel.TreeID]kernel.Seq{"a": 2}, []TreeStamp{{"a", 2}}, nil, nil},
		{"moved and new", map[kernel.TreeID]kernel.Seq{"a": 2, "b": 1},
			[]TreeStamp{{"b", 1}, {"c", 1}, {"a", 3}}, []kernel.TreeID{"a", "c"}, nil},
		{"gone", map[kernel.TreeID]kernel.Seq{"a": 2, "b": 1}, []TreeStamp{{"b", 1}}, nil, []kernel.TreeID{"a"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			changed, removed := Diff(c.seen, c.now)
			if !slices.Equal(changed, c.changed) || !slices.Equal(removed, c.removed) {
				t.Fatalf("Diff = %v, %v; want %v, %v", changed, removed, c.changed, c.removed)
			}
		})
	}
}

func TestFoldSkipsMemoryMaintenanceOrigin(t *testing.T) {
	facts := []Fact{
		BranchForked{Branch: "m1", Owner: "alice", Tree: "tm", Origin: OriginMemoryMaintenance, At: t0},
		RunStarted{Branch: "m1", Run: "r1", At: t0},
		MessageCommitted{Branch: "m1", Head: 1, At: t0,
			Nodes: []wire.CommittedNode{{No: 1, Role: wire.RoleUser, Visible: true, Preview: "extract", Turn: true}}},
		TitleSet{Branch: "m1", Title: "hidden"},
		RunEnded{Branch: "m1", Run: "r1", Outcome: OutcomeCompleted},
		BranchDeleted{Branch: "m1"},
	}
	if cs := FoldAll(nil, facts); len(cs) != 0 {
		t.Fatalf("FoldAll for memory maintenance produced %+v, want none", cs)
	}
}
