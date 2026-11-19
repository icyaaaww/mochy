package storetest

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// rejectedNotRedone: a row the database refuses, a duplicate key or a NULL
// in a NOT NULL column, fails the Tx with ErrRejected on both engines. The
// same statement fails again, so fn runs once, and the Tx's other writes
// do not survive.
func rejectedNotRedone(t *testing.T, db store.DB) {
	taken := uniq("kv")
	mustTx(t, db, func(_ context.Context, tx store.Tx) error { return putKV(tx, taken, "v") })
	for name, refuse := range map[string]func(tx store.Tx) error{
		"duplicate key": func(tx store.Tx) error { return putKV(tx, taken, "again") },
		"null in not null": func(tx store.Tx) error {
			_, err := query.Of(tx).Exec("INSERT INTO st_kv (k, v, version) VALUES (?, NULL, 1)", uniq("kv"))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			fresh, runs := uniq("kv"), 0
			err := db.InTx(testCtx(t), func(_ context.Context, tx store.Tx) error {
				runs++
				if err := putKV(tx, fresh, "v"); err != nil {
					return err
				}
				return refuse(tx)
			})
			if !errors.Is(err, store.ErrRejected) || errors.Is(err, store.ErrRetryable) || runs != 1 {
				t.Fatalf("refused row: err %v after %d runs; want ErrRejected, not retryable, after 1", err, runs)
			}
			kvMissing(t, db, fresh)
		})
	}
}
