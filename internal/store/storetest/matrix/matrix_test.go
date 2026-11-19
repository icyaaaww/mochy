package matrix

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
)

// TestPGContract runs the store contract on PG; the SQLite provider runs
// it in its own package. Each case gets a database of its own, reopened by
// later calls of the same case.
func TestPGContract(t *testing.T) {
	var mu sync.Mutex
	dsns := map[*testing.T]string{}
	storetest.Run(t, func(t *testing.T, ttl time.Duration) store.DB {
		mu.Lock()
		dsn, ok := dsns[t]
		mu.Unlock()
		if !ok {
			dsn = PGDatabase(t)
			mu.Lock()
			dsns[t] = dsn
			mu.Unlock()
		}
		if ttl != 0 {
			dsn += "&liveness_ttl=" + ttl.String()
		}
		db, err := pg.Open(t.Context(), dsn, []store.Migrations{storetest.Migrations()})
		if err != nil {
			t.Fatalf("pg.Open: %v", err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	})
}

// TestRun: each engine gets a migrated isolated instance, and a second
// Isolate of it is refused.
func TestRun(t *testing.T) {
	var mu sync.Mutex
	ran := map[store.Engine]bool{}
	Run(t, []store.Migrations{storetest.Migrations()}, func(t *testing.T, db store.DB) {
		// Runtime cleanup may still use its store after the fixture returns.
		t.Cleanup(func() {
			err := db.InTx(context.WithoutCancel(t.Context()), func(_ context.Context, tx store.Tx) error {
				_, err := query.Of(tx).Exec("DELETE FROM st_kv WHERE k = ?", "k")
				return err
			})
			if err != nil {
				t.Errorf("store closed before fixture cleanup: %v", err)
			}
		})
		err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
			_, err := query.Of(tx).Exec("INSERT INTO st_kv (k, v, version) VALUES (?, ?, 1)", "k", "v")
			return err
		})
		if err != nil {
			t.Fatalf("write to the suite's table: %v", err)
		}
		if _, _, err := db.Isolate(t.Context(), "nested"); !errors.Is(err, store.ErrNestedIsolation) {
			t.Fatalf("Isolate of the instance: err = %v, want ErrNestedIsolation", err)
		}
		mu.Lock()
		ran[db.Engine()] = true
		mu.Unlock()
	})
	if !ran[store.EngineSQLite] {
		t.Error("sqlite side did not run")
	}
	if os.Getenv(DSNEnv) != "" && !ran[store.EnginePG] {
		t.Errorf("pg side did not run with %s set", DSNEnv)
	}
}
