package worker_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	usagedata "github.com/mochyai/mochy/internal/usage/data"
	"github.com/mochyai/mochy/internal/usage/domain"
	"github.com/mochyai/mochy/internal/usage/worker"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// TestAttemptEndHook: usage's hook, given the attempt-end Tx, marks the
// ended attempt's open requests (the event's lease) interrupted at the
// event's end time and leaves another attempt's alone, the taker's
// included.
func TestAttemptEndHook(t *testing.T) {
	matrix.Run(t, []store.Migrations{usagedata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := context.Background()
		ended, next := kernel.LeaseRef{Key: "w", Gen: 4}, kernel.LeaseRef{Key: "w", Gen: 5}
		err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			for id, ref := range map[string]kernel.LeaseRef{"q-1": ended, "q-next": next} {
				if err := usagedata.Bind(tx).Records().Insert(ctx, open(t, id, ref).Record); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		at := t0.Add(time.Minute)
		err = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			// On a takeover the hook's lease is the taker's; the ended
			// attempt's is the event's.
			return worker.AttemptEnd(ctx, tx, workdomain.AttemptEnded{ItemID: "i", Lease: ended, EndedAt: at}, next)
		})
		if err != nil {
			t.Fatal(err)
		}
		for id, want := range map[domain.RequestID]domain.Status{"q-1": domain.StatusInterrupted, "q-next": domain.StatusOpen} {
			var got domain.Status
			err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
				rec, _, err := usagedata.Bind(tx).Records().Get(ctx, id)
				if err == nil {
					got = rec.Status()
				}
				return err
			})
			if err != nil || got != want {
				t.Errorf("%s: status %v, %v; want %v", id, got, err, want)
			}
		}
	})
}
