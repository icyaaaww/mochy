package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// A ghost is another process seen only through the rows the contract
// defines: a liveness row in store_processes and the keys store_leases
// names it as holder of. One DB handle has one identity, so the cases
// stand for a second process this way on both engines; SQLite keeps a
// second process out of the state directory.
type ghost struct {
	db     store.DB
	holder string
}

// newGhost registers a live process with an hour to go.
func newGhost(t *testing.T, db store.DB) ghost {
	t.Helper()
	g := ghost{db: db, holder: uniq("ghost")}
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`INSERT INTO store_processes (holder, expires_at) VALUES (?, ?)`,
			g.holder, time.Now().Add(time.Hour))
		return err
	})
	return g
}

// take makes the ghost the holder of key at the next gen.
func (g ghost) take(t *testing.T, key string) kernel.LeaseRef {
	t.Helper()
	ref := kernel.LeaseRef{Key: key}
	mustTx(t, g.db, func(_ context.Context, tx store.Tx) error {
		return query.Of(tx).QueryRow(`INSERT INTO store_leases (key, holder, gen) VALUES (?, ?, 1)
			ON CONFLICT (key) DO UPDATE SET gen = store_leases.gen + 1, holder = excluded.holder
			RETURNING gen`, key, g.holder).Scan(&ref.Gen)
	})
	return ref
}

// die expires the ghost's liveness row, as a crash leaves it.
func (g ghost) die(t *testing.T) { setExpiry(t, g.db, g.holder, time.Now().Add(-time.Hour)) }

// setExpiry moves holder's liveness row.
func setExpiry(t *testing.T, db store.DB, holder string, at time.Time) {
	t.Helper()
	mustTx(t, db, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`UPDATE store_processes SET expires_at = ? WHERE holder = ?`, at, holder)
		return err
	})
}

// deadKey is key held at gen 1 by a process that has died.
func deadKey(t *testing.T, db store.DB, key string) kernel.LeaseRef {
	g := newGhost(t, db)
	ref := g.take(t, key)
	g.die(t)
	return ref
}

// liveKey is key held at gen 1 by a live other process.
func liveKey(t *testing.T, db store.DB, key string) (kernel.LeaseRef, ghost) {
	g := newGhost(t, db)
	return g.take(t, key), g
}

// hold Holds key for the rest of the test, as a holder that keeps using
// it, so the renewal's reconciliation leaves it alone.
func hold(t *testing.T, db store.DB, key string) context.Context {
	held, done := db.Process().Hold(context.Background(), key)
	t.Cleanup(done)
	return held
}

// acquireIn Acquires key in tx after Holding it for the rest of the test.
func acquireIn(t *testing.T, db store.DB, tx store.Tx, key string, opts ...store.AcquireOption) (kernel.LeaseRef, error) {
	return Take(t, db, tx, key, opts...)
}
