package pg_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// TestRedoContract runs the InTx redo cases with a COMMIT fault on the PG
// engine.
func TestRedoContract(t *testing.T) {
	storetest.RunRedo(t, func(t *testing.T, f *storetest.CommitFault) store.DB {
		dsn := matrix.PGDatabase(t) + "&liveness_ttl=" + storetest.LivenessTTL.String()
		db, err := pg.OpenWrapped(nil, f.Wrap)(t.Context(), dsn, []store.Migrations{storetest.Migrations()})
		if err != nil {
			t.Fatalf("open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	})
}
