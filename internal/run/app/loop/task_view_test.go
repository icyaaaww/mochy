package loop_test

import (
	"testing"

	activitydata "github.com/mochyai/mochy/internal/activity/data"
	"github.com/mochyai/mochy/internal/kernel"
	loopapp "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/tool"
)

// treeVersion is the version readers poll for the tree's task list.
func treeVersion(t *testing.T, d fx, tree kernel.TreeID) kernel.Seq {
	t.Helper()
	ss, err := activitydata.New(d.DB).Stamps(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ss {
		if s.Tree == tree {
			return s.Version
		}
	}
	t.Fatalf("no stamp for %s in %+v", tree, ss)
	return 0
}

// A foreground call's end is not a task-list change: it writes no task
// fact, so it moves no version, while a background hand-off does because
// the task list gains an entry. The results carry no node, so no message
// fact can move the version either and what is left is the task fact.
// (Old TestOnlyListedEndsInvalidateTheConversation.)
func TestForegroundEndDoesNotMoveTheTaskView(t *testing.T) {
	t.Parallel()
	t.Run("a foreground end", func(t *testing.T) {
		t.Parallel()
		both(t, func(t *testing.T, d fx) {
			w := write(t, d, "fg")
			rs := adopted(t, d, &w, 1)
			before := treeVersion(t, d, w.Tree)
			rs[0].Effect = loopapp.EffectEnd
			if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
				t.Fatal(err)
			}
			if got := treeVersion(t, d, w.Tree); got != before {
				t.Fatalf("a foreground end moved the task view %d -> %d", before, got)
			}
		})
	})
	t.Run("a background hand-off", func(t *testing.T) {
		t.Parallel()
		both(t, func(t *testing.T, d fx) {
			w := write(t, d, "bg")
			rs := adopted(t, d, &w, 1)
			before := treeVersion(t, d, w.Tree)
			rs[0].Effect = loopapp.EffectBackground
			rs[0].Deferred = &tool.Deferred{Kind: tool.DeferBackground, Exec: rs[0].Exec, Pos: rs[0].Key.Pos(), Handle: []byte("h1")}
			if _, err := writes(d).RecordResults(ctx, w, rs); err != nil {
				t.Fatal(err)
			}
			if got := treeVersion(t, d, w.Tree); got != before+1 {
				t.Fatalf("a background hand-off moved the task view %d -> %d, want one move", before, got)
			}
		})
	})
}
