package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
)

// cancelledReadsKeepCommitsVisible: Reads whose ctx ends mid-statement
// never leave a later Read blind to a row committed before it starts.
func cancelledReadsKeepCommitsVisible(t *testing.T, db store.DB) {
	// It pins a SQLite driver defect fixed in modernc.org/sqlite v1.40.1: rows
	// of a statement whose ctx ended after a row step leaked and kept their
	// pooled connection's read snapshot. On PG a cancelled statement closes
	// its connection, so this load only measures reconnect cost there.
	skipUnless(t, db, store.EngineSQLite, "pins a SQLite driver defect")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, "hot", "v") })
	stop := make(chan struct{})
	var bg sync.WaitGroup
	for range 8 {
		bg.Add(1)
		go func() {
			defer bg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%300)*time.Microsecond)
				_ = db.Read(ctx, func(_ context.Context, q store.Snapshot) error { _, err := getKV(q, "hot"); return err })
				cancel()
			}
		}()
	}
	defer func() { close(stop); bg.Wait() }()

	misses := 0
	for i := range 300 {
		k := fmt.Sprintf("k-%d", i)
		mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, k, "v") })
		err := db.Read(testCtx(t), func(_ context.Context, q store.Snapshot) error { _, err := getKV(q, k); return err })
		switch {
		case errors.Is(err, store.ErrNotFound):
			misses++
		case err != nil:
			t.Fatalf("Read %s: %v", k, err)
		}
	}
	if misses > 0 {
		t.Fatalf("%d of 300 rows read as not found right after their commit", misses)
	}
}
