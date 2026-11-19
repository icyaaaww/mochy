package data_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// testBatchSettled: Settled returns at once with nothing in flight, waits
// while a flush is held behind another Tx, and returns once that flush's
// chunks are durable.
func testBatchSettled(t *testing.T, e *env) {
	b := e.st.Batcher()
	id, l := openedStream(t, e)
	must(t, "idle", b.Settled(bg))

	holding, release := make(chan struct{}), make(chan struct{})
	held := make(chan error, 1)
	go func() {
		held <- e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
			u := e.st.Bind(tx)
			// Lock the stream head the flush advances, so the flush takes
			// its write and then waits for this Tx (SQLite's one writer
			// blocks it anyway).
			var head int64
			if err := query.Of(u.Tx()).QueryRow(`SELECT head FROM execution_stream_heads WHERE key = ?`+
				query.Pick(e.db.Engine(), " FOR UPDATE", ""), string(id)).Scan(&head); err != nil {
				return err
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	res := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "x")})
	flushed := make(chan error, 1)
	go func() { flushed <- b.Flush(bg) }()

	// The flush has taken the write once Settled can no longer return.
	for deadline := time.Now().Add(10 * time.Second); ; {
		ctx, cancel := context.WithTimeout(bg, 20*time.Millisecond)
		err := b.Settled(ctx)
		cancel()
		if errors.Is(err, context.DeadlineExceeded) {
			break
		}
		must(t, "settled before the flush took the write", err)
		if time.Now().After(deadline) {
			t.Fatal("the flush never went in flight")
		}
	}
	close(release)
	must(t, "settled", b.Settled(bg))
	if n := tail(t, e, id); n != 2 {
		t.Fatalf("tail %d after Settled, want 2", n)
	}
	must(t, "holder", <-held)
	must(t, "flush", <-flushed)
	must(t, "write", result(t, "write", res))
}
