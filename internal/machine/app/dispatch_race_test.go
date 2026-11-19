package app_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
)

// meetAtGetCall holds each transaction at its first GetCall until two have
// arrived, so both read the same call row before either saves it.
type meetAtGetCall struct {
	app.Tx
	arrive func()
}

func (tx meetAtGetCall) GetCall(ctx context.Context, id domain.CallID) (*domain.Call, int64, error) {
	tx.arrive()
	return tx.Tx.GetCall(ctx, id)
}

// Two dispatchers of one machine, the entry's after a connect and the hint
// loop's, read the same Queued call. The one that loses the save finds the
// call taken: it sends nothing and fails nothing, and the daemon gets the
// call once. On PG the loser's save matches no row; SQLite never lets two
// writers read the same version.
func TestConcurrentDispatchSendsOnce(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		var arrived atomic.Int32
		meet := make(chan struct{})
		arrive := func() {
			if arrived.Add(1) == 2 {
				close(meet)
			}
			select {
			case <-meet:
			case <-time.After(testkit.Patience):
				t.Error("the dispatchers never read the call together")
			}
		}
		holder := w.service("holder", func(cfg *app.Config) {
			bind := cfg.Bind
			cfg.Bind = func(tx store.Tx) app.Tx { return meetAtGetCall{bind(tx), arrive} }
		})
		caller := w.process("caller")
		id := w.local(holder)
		c := &conn{}
		epoch := w.connect(holder, id, c)
		req := execReq("dispatched-once", id)
		done := streamAsync(t, caller, req)
		w.queued(req.CallID)

		var dispatch sync.WaitGroup
		errs := make([]error, 2)
		for i := range errs {
			dispatch.Go(func() { errs[i] = holder.DispatchQueued(t.Context(), id) })
		}
		dispatch.Wait()
		for _, err := range errs {
			if err != nil {
				t.Fatalf("dispatch: %v", err)
			}
		}
		if calls, _, _, _ := c.snapshot(); len(calls) != 1 {
			t.Fatalf("daemon got the call %d times", len(calls))
		}
		if err := holder.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "once", completed())); err != nil {
			t.Fatal(err)
		}
		requireOneEnd(t, done)
	})
}
