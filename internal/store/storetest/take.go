package storetest

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// Take Holds key for the rest of t and Acquires it in tx as db's process,
// as a writer that keeps using the key does. For the repository tests of
// other contexts.
func Take(t testing.TB, db store.DB, tx store.Tx, key string, opts ...store.AcquireOption) (kernel.LeaseRef, error) {
	t.Helper()
	_, done := db.Process().Hold(context.Background(), key)
	t.Cleanup(done)
	return db.Leases().Acquire(tx, key, opts...)
}

// TakeOver makes another process the holder of key at the next gen, as a
// takeover elsewhere does: refs of the old gen are fenced from then on.
// One DB handle is one process, so the other is its rows only. dead leaves
// that process's liveness row expired, so this process may take key back.
func TakeOver(t testing.TB, db store.DB, key string, dead bool) kernel.LeaseRef {
	t.Helper()
	holder, at := uniq("other"), time.Now().Add(time.Hour)
	if dead {
		at = time.Now().Add(-time.Hour)
	}
	ref := kernel.LeaseRef{Key: key}
	err := db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		if _, err := query.Of(tx).Exec(`INSERT INTO store_processes (holder, expires_at) VALUES (?, ?)`, holder, at); err != nil {
			return err
		}
		return query.Of(tx).QueryRow(`INSERT INTO store_leases (key, holder, gen) VALUES (?, ?, 1)
			ON CONFLICT (key) DO UPDATE SET gen = store_leases.gen + 1, holder = excluded.holder
			RETURNING gen`, key, holder).Scan(&ref.Gen)
	})
	if err != nil {
		t.Fatalf("take over %s: %v", key, err)
	}
	return ref
}

// Crash leaves key, at its gen, to a process that has died, as when the
// process holding it crashed, and returns that process's holder: the key
// can be taken over and refs of its gen still pass the fence until then.
func Crash(t testing.TB, db store.DB, key string) string {
	t.Helper()
	holder := uniq("crashed")
	err := db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
		if _, err := query.Of(tx).Exec(`INSERT INTO store_processes (holder, expires_at) VALUES (?, ?)`, holder, time.Now().Add(-time.Hour)); err != nil {
			return err
		}
		res, err := query.Of(tx).Exec(`UPDATE store_leases SET holder = ? WHERE key = ?`, holder, key)
		if err != nil {
			return err
		}
		return query.ExpectOne(res)
	})
	if err != nil {
		t.Fatalf("crash the holder of %s: %v", key, err)
	}
	return holder
}
