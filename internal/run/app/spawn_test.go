package app_test

import (
	"context"
	"reflect"
	"testing"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/store"
)

// A delegated admission lists the child branch with where it came from,
// read from the parent's run row and the plan's call, although the child's
// own row is written after the fork in that Tx; the parent run is a root
// run, so the child is one level below it.
func TestDelegatedForkListsItsSpawn(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		w, _, child := delegated(t, d)
		var e actdomain.Entry
		var ok bool
		err := d.Loop().InTx(ctx, func(ctx context.Context, tx store.Tx, _ *actapp.Listing) (err error) {
			e, ok, err = d.Activity(tx).Entries.Get(ctx, child.Branch)
			return err
		})
		if err != nil || !ok {
			t.Fatalf("child entry: %v, listed %v", err, ok)
		}
		want := &actdomain.Spawn{ParentTree: w.Tree, ParentBranch: w.Branch, RootTree: w.Tree, Depth: 1, ToolCall: "call-1"}
		if !reflect.DeepEqual(e.Spawn, want) {
			t.Fatalf("spawn %#v, want %#v", e.Spawn, want)
		}
	})
}
