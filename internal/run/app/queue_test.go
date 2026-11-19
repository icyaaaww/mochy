package app_test

import (
	"context"
	"errors"
	actapp "github.com/mochyai/mochy/internal/activity/app"
	"testing"

	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// The Tx that queues input enqueues the branch's run.wake: once per
// branch however many items, under the wake job's key, and not at all
// when the Tx rolls back or the item was already queued.
func TestQueueInputWakesTheBranch(t *testing.T) {
	t.Parallel()
	both(t, func(t *testing.T, d fx) {
		queue := func(key string, fail error) (bool, error) {
			var inserted bool
			err := d.Loop().InTx(ctx, func(ctx context.Context, _ store.Tx, l *actapp.Listing) error {
				var err error
				_, inserted, err = runapp.QueueInput(d.Stores, ctx, l, inboxapp.NewItem{Owner: owner, Branch: "b-wake",
					Kind: inboxdomain.Turn, Mode: inboxdomain.Queued, Content: inboxdomain.Content{Text: "hi"},
					Key: inboxdomain.IdempotencyKey(key)})
				if err == nil {
					err = fail
				}
				return err
			})
			return inserted, err
		}
		job := runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: "b-wake"}
		ref := workapp.RefKey(runapp.KindWake, workdomain.DedupeKey(job.DedupeKey()))
		boom := errors.New("boom")
		if _, err := queue("k0", boom); !errors.Is(err, boom) {
			t.Fatal(err)
		}
		if _, _, err := d.Work.Get(ctx, ref); err == nil {
			t.Fatal("a rolled-back queue left a run.wake")
		}
		for _, k := range []string{"k1", "k2", "k1"} {
			if _, err := queue(k, nil); err != nil {
				t.Fatal(err)
			}
		}
		it, _, err := d.Work.Get(ctx, ref)
		if err != nil {
			t.Fatalf("run.wake after the commit: %v", err)
		}
		if got, err := runapp.DecodeWake(it.Payload()); err != nil || got != job {
			t.Fatalf("payload %+v, %v", got, err)
		}
	})
}
