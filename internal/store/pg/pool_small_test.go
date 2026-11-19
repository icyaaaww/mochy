package pg_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// max_conns 0 is unset, the default; 1 is one pooled connection: both
// open, migrate and serve, as the old server's pool took them
// (internal/conf/conf.go:171, internal/data/db.go:57; F:platform#25,
// code:platform#45).
func TestOpenSmallPool(t *testing.T) {
	for _, n := range []string{"0", "1"} {
		t.Run("max_conns="+n, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			db := open(t, matrix.PGDatabase(t)+"&max_conns="+n)
			if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
				_, err := query.Of(tx).Exec(`SELECT 1`)
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
