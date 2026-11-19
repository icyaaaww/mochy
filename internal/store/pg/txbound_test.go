package pg_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// TestServerTxBound: every session carries max_tx as the server's idle Tx
// bound, so a holder frozen mid-Tx cannot keep its row locks past max_tx.
func TestServerTxBound(t *testing.T) {
	db := open(t, matrix.PGDatabase(t)+"&max_tx=7s")
	var got string
	mustTx(t, db, func(tx store.Tx) error {
		return query.Of(tx).QueryRow("SHOW idle_in_transaction_session_timeout").Scan(&got)
	})
	if got != "7s" {
		t.Fatalf("idle_in_transaction_session_timeout = %q, want 7s", got)
	}
}
