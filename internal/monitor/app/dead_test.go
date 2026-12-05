package app_test

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

func TestDeadItemEndsItsMonitorFailed(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		key := tick(m, m.NextAt)
		itemID := f.item(m.ID).ID()
		before := f.version(tree)
		attempts := 0
		for ; attempts < 30; attempts++ {
			it, _, err := f.work.Get(f.ctx(), workapp.RefID(itemID))
			if err != nil {
				t.Fatal(err)
			}
			if it.State() == workdomain.Dead {
				break
			}
			f.to(it.Due())
			ctx, cancel := context.WithCancelCause(f.ctx())
			out := f.fireAsync(ctx)
			f.world.waitRead(t, key)
			cancel(workapp.ErrTimedOut)
			if o := <-out; o.Kind != workdomain.OutcomeFailed || !o.Retryable {
				t.Fatalf("attempt %d: %+v", attempts+1, o)
			}
		}
		if attempts != 21 {
			t.Fatalf("dead after %d timed-out attempts, want 21", attempts)
		}
		r := f.row(m.ID)
		if r.EndReason != domain.EndFailed || r.Fires != 0 {
			t.Fatalf("a dead item left its monitor %q", r.EndReason)
		}
		if f.version(tree) == before {
			t.Fatal("the end did not move the list version")
		}
		if f.world.started(key) != 1 {
			t.Fatalf("the tick's attempts ran its check %d times", f.world.started(key))
		}
	})
}

func TestVoidedItemLeavesItsMonitor(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		err := f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
			return f.queue.VoidTx(ctx, tx, workapp.RefKey(app.KindFire, workdomain.DedupeKey(domain.WorkKey(m.ID))))
		})
		if err != nil {
			t.Fatal(err)
		}
		if r := f.row(m.ID); !r.Active() {
			t.Fatalf("a cancelled item ended its monitor %q", r.EndReason)
		}
	})
}

func TestFireCutOffByItsTimeoutRetries(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		f.to(m.NextAt)
		key := tick(m, m.NextAt)
		ctx, cancel := context.WithCancelCause(f.ctx())
		defer cancel(nil)
		out := f.fireAsync(ctx)
		f.world.waitRead(t, key)
		cancel(workapp.ErrTimedOut)
		if o := <-out; o.Kind != workdomain.OutcomeFailed || !o.Retryable {
			t.Fatalf("a timed-out attempt: %+v", o)
		}
		if !f.world.alive(key) || f.row(m.ID).LastTickAt != m.LastTickAt {
			t.Fatal("a timed-out attempt stopped its check or committed the tick")
		}
	})
}
