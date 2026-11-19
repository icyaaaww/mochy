package domain

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// climbTree is old TestDeleteBranchKeepsWhatOthersReach's tree: main
// (u1 a1 u2 a2), edit forked at a1, retry forked at u2 with its own a3
// (retry:2), plus extra.
func climbTree(extra ...MapRow) TreeMap {
	t1 := time.Unix(100, 0)
	rows := []MapRow{
		grownRow("main", "", NodeRef{}, 4, t1),
		grownRow("edit", "main", ref("main", 2), 2, t1),
		grownRow("retry", "main", ref("main", 3), 2, t1),
	}
	return NewTreeMap("t", append(rows, extra...))
}

func TestPlanBranchDelete(t *testing.T) {
	t1 := time.Unix(100, 0)
	grown := grownRow("grown", "retry", ref("retry", 2), 2, t1)
	first := grownRow("first", "retry", ref("retry", 2), 2, t1)
	second := grownRow("second", "retry", ref("retry", 2), 2, t1)
	idleOnA3 := grownRow("idle", "retry", ref("retry", 2), 0, t1)
	delegate := row("d", "grown", ref("grown", 2), wire.BranchDelegate, 3, false)
	goneRetry := grownRow("retry", "main", ref("main", 3), 2, t1)
	goneRetry.Deleted = true
	none := func(kernel.BranchID) bool { return false }
	only := func(b kernel.BranchID) func(kernel.BranchID) bool {
		return func(x kernel.BranchID) bool { return x == b }
	}
	cases := []struct {
		name       string
		m          TreeMap
		del        kernel.BranchID
		running    func(kernel.BranchID) bool
		tombstones []kernel.BranchID
		deleteTree bool
		err        error
	}{
		// Conversation row 15: grown from a3 takes retry along; main goes on
		// past u2, so the climb stops there.
		{"climbs", climbTree(grown), "grown", none, []kernel.BranchID{"grown", "retry"}, false, nil},
		{"climb stops at a sibling", climbTree(first, second), "first", none, []kernel.BranchID{"first"}, false, nil},
		{"running parent stays", climbTree(grown), "grown", only("retry"), []kernel.BranchID{"grown"}, false, nil},
		// An empty branch on a3 running there grows from it; an idle one
		// does not, and goes with what it hangs on.
		{"running empty sibling stops", climbTree(grown, idleOnA3), "grown", only("idle"), []kernel.BranchID{"grown"}, false, nil},
		{"idle empty sibling goes", climbTree(grown, idleOnA3), "grown", none, []kernel.BranchID{"grown", "retry", "idle"}, false, nil},
		// 钉待定行为：code:conversation#49 — a delegate branch goes with its user
		// branch today; the checklist marks that rule reversed or undecided.
		{"delegate goes with its user branch", climbTree(grown, delegate), "grown", none,
			[]kernel.BranchID{"grown", "retry", "d"}, false, nil},
		// retry's a3 is read by nobody else, but deleting a leaf never climbs
		// into a branch that forked mid-way: edit forked at a1, below main's tail.
		{"fork below the tail does not climb", climbTree(), "edit", none, []kernel.BranchID{"edit"}, false, nil},
		{"root with children keeps them", climbTree(), "main", none, []kernel.BranchID{"main"}, false, nil},
		{"last user branch", NewTreeMap("t", []MapRow{grownRow("main", "", NodeRef{}, 4, t1),
			row("d", "main", ref("main", 4), wire.BranchDelegate, 2, false)}), "main", none,
			[]kernel.BranchID{"main", "d"}, true, nil},
		{"climb to the last", NewTreeMap("t", []MapRow{grownRow("main", "", NodeRef{}, 4, t1),
			grownRow("tail", "main", ref("main", 4), 1, t1)}), "tail", nil,
			[]kernel.BranchID{"tail", "main"}, true, nil},
		{"already deleted", climbTree(goneRetry), "retry", none, nil, false, ErrBranchDeleted},
		{"missing", climbTree(), "zz", none, nil, false, ErrBranchDeleted},
	}
	for _, c := range cases {
		plan, err := PlanBranchDelete(c.m, c.del, c.running)
		if !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.err)
			continue
		}
		if err != nil {
			continue
		}
		if !reflect.DeepEqual(plan.Tombstones, c.tombstones) || plan.DeleteTree != c.deleteTree {
			t.Errorf("%s: tombstones %v tree %v, want %v %v", c.name, plan.Tombstones, plan.DeleteTree, c.tombstones, c.deleteTree)
		}
		if len(plan.Events) != len(plan.Tombstones) {
			t.Fatalf("%s: %d events for %d tombstones", c.name, len(plan.Events), len(plan.Tombstones))
		}
		for i, ev := range plan.Events {
			if ev.Branch != plan.Tombstones[i] || ev.Tree != "t" || len(ev.Purgeable) != 0 {
				t.Errorf("%s: event %d = %+v", c.name, i, ev)
			}
		}
	}
}
