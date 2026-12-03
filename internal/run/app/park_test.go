package app_test

import (
	"context"
	"sync/atomic"
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/store"
)

// txCounter is the store with its writer Txs counted.
type txCounter struct {
	store.DB
	n atomic.Int64
}

func (c *txCounter) InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error {
	c.n.Add(1)
	return c.DB.InTx(ctx, fn, opts...)
}

// TestParkAdmitsChildrenInOneTx: a park on three delegation calls
// admits the three child runs in one Tx, and a takeover redoing the park
// opens none.
func TestParkAdmitsChildrenInOneTx(t *testing.T) {
	t.Parallel()
	oneRig(t, func(t *testing.T, r *rig) {
		w := answered(t, r.fx, "1")
		park := delegationPark(t, w.Ref.Run, "c1", "c2", "c3")
		r.drive = func(loop.DriveInput) (loop.DriveResult, error) { return park, nil }
		c := &txCounter{DB: r.DB}
		r.Stores.Tx = c
		if res := r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease}); res.Kind != runapp.ResultWait {
			t.Fatalf("park = %+v", res)
		}
		if n := c.n.Load(); n != 1 {
			t.Fatalf("park opened %d Txs, want 1", n)
		}
		for _, d := range park.Outcome.Delegations {
			e := execution(t, r.fx, d.Exec)
			if e == nil || e.Parent() != kernel.ExecOf(w.Ref.Run) || e.Delivery() != execdomain.Foreground {
				t.Fatalf("child %s not admitted under the parent: %+v", d.Exec, e)
			}
		}
		c.n.Store(0)
		if res := r.attempt(t, runapp.Attempt{Run: w.Ref.Run, Lease: w.Ref.Lease}); res.Kind != runapp.ResultWait || c.n.Load() != 0 {
			t.Fatalf("redo = %+v with %d Txs, want a wait with none", res, c.n.Load())
		}
	})
}
