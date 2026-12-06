package data_test

import (
	"context"
	"testing"

	monitordata "github.com/mochyai/mochy/internal/monitor/data"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Two holders that read the stream from the same cursor both commit a
// delivery from it at once: the second waits for the first's row lock,
// finds the cursor moved and commits nothing, so exactly one notice goes.
func TestStreamDeliveriesFromOneCursorPG(t *testing.T) {
	var lw storetest.LockWaits
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		if db.Engine() != store.EnginePG {
			t.Skip("needs concurrent writers")
		}
		m := insert(t, db, newConv().stream(t, t0, nil))
		first, second := m, m
		first.StreamOffset, first.Fires = 100, 1
		second.StreamOffset, second.Fires = 250, 1
		locked, release := make(chan struct{}), make(chan struct{})
		held := make(chan bool, 1)
		go func() {
			var won bool
			err := db.InTx(context.Background(), func(_ context.Context, tx store.Tx) (err error) {
				won, err = monitordata.Bind(tx).Advance(first, m)
				close(locked)
				<-release
				return err
			})
			if err != nil {
				t.Error(err)
			}
			held <- won
		}()
		<-locked
		late := make(chan bool, 1)
		go func() {
			var won bool
			err := db.InTx(lw.Watch(context.Background()), func(_ context.Context, tx store.Tx) (err error) {
				won, err = monitordata.Bind(tx).Advance(second, m)
				return err
			})
			if err != nil {
				t.Error(err)
			}
			late <- won
		}()
		lw.Await(t, 1)
		close(release)
		a, b := <-held, <-late
		if !a || b {
			t.Fatalf("the holder committed %v, the one behind it %v; want only the holder", a, b)
		}
		if got := get(t, db, m.ID); got.StreamOffset != first.StreamOffset || got.Fires != 1 {
			t.Fatalf("cursor %d after %d fires, want the holder's", got.StreamOffset, got.Fires)
		}
	}, matrix.Wrap(lw.Wrap))
}
