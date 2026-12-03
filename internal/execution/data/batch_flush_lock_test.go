package data_test

import (
	"context"
	"sync"
	"testing"
	"time"

	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// TestBatchFlushSkipsLockedStream: a lease row another transaction holds
// keeps only its own stream's writes queued. The flush commits the other
// streams without waiting, and writes the held one once the row is free.
func TestBatchFlushSkipsLockedStream(t *testing.T) {
	t.Parallel()
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		if db.Engine() != store.EnginePG {
			t.Skip("PG only: SQLite's single writer serializes every write Tx by design")
		}
		e := newEnv(t, db)
		b := e.st.Batcher()
		a, la := openedStream(t, e)
		c, lc := openedStream(t, e)

		// A takeover updates the row. A share lock alone does not conflict
		// with the batch's share read, so the held lock must be the
		// update's.
		held, release := make(chan struct{}), make(chan struct{})
		markHeld := sync.OnceFunc(func() { close(held) })
		let := sync.OnceFunc(func() { close(release) })
		holderCtx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			done <- db.InTx(holderCtx, func(_ context.Context, tx store.Tx) error {
				if _, err := query.Of(tx).Exec(`UPDATE store_leases SET gen = gen WHERE key = ?`, la.Key); err != nil {
					return err
				}
				markHeld()
				<-release
				return nil
			})
		}()
		drained := false
		defer func() {
			let()
			if !drained {
				<-done
			}
		}()
		select {
		case <-held:
		case err := <-done:
			drained = true
			t.Fatalf("holder ended before it held the row: %v", err)
		}

		ra := b.Write(a, la, []domain.Chunk{data(2, la.Gen, 1, "a1")})
		rc := b.Write(c, lc, []domain.Chunk{data(2, lc.Gen, 1, "c1")})
		pendingAnswer(t, "a before the flush", ra)
		pendingAnswer(t, "c before the flush", rc)

		ctx, cancelFlush := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancelFlush()
		must(t, "flush beside the held lease", b.Flush(ctx))
		must(t, "c beside the held lease", result(t, "c beside the held lease", rc))
		pendingAnswer(t, "a beside the held lease", ra)
		if got := tail(t, e, a); got != 1 {
			t.Fatalf("a tail %d while its lease row is held, want 1", got)
		}
		if got := tail(t, e, c); got != 2 {
			t.Fatalf("c tail %d, want 2", got)
		}

		let()
		drained = true
		must(t, "release the lease row", <-done)
		freeCtx, cancelFree := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancelFree()
		must(t, "flush after the lease is free", b.Flush(freeCtx))
		must(t, "a after the lease is free", result(t, "a after the lease is free", ra))
		if got := tail(t, e, a); got != 2 {
			t.Fatalf("a tail %d after the lease is free, want 2", got)
		}
	})
}
