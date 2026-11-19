package pg_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/bustest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// busEnv gives every test a database of its own: instance "a" is its
// public schema, any other instance a schema beside it, as Isolate makes
// one. Buses on one schema are processes of one instance.
func busEnv() bustest.Env {
	var mu sync.Mutex
	dbs := map[*testing.T]string{}
	// dbOf holds mu by defer: PGDatabase skips the test without a DSN,
	// which ends the goroutine.
	dbOf := func(t *testing.T) string {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := dbs[t]; !ok {
			dbs[t] = matrix.PGDatabase(t)
		}
		return dbs[t]
	}
	dsnOf := func(t *testing.T, instance string) string {
		dsn := dbOf(t)
		if instance == "a" {
			return dsn
		}
		db := open(t, dsn)
		mustTx(t, db, func(tx store.Tx) error {
			_, err := query.Of(tx).Exec("CREATE SCHEMA IF NOT EXISTS bus_" + instance)
			return err
		})
		return dsn + "&search_path=bus_" + instance
	}
	return bustest.Env{
		Shared: true,
		Open: func(t *testing.T, instance string, slow bool) hintbus.Bus {
			dsn := dsnOf(t, instance)
			if slow {
				dsn += "&hint_flush=1h"
			}
			b, err := pg.StartBus(t.Context(), dsn)
			if err != nil {
				t.Fatalf("StartBus: %v", err)
			}
			t.Cleanup(func() { _ = b.Close() })
			return b
		},
		Break: func(t *testing.T, instance string) {
			terminateListeners(t, dsnOf(t, instance))
		},
	}
}

// terminateListeners ends the LISTEN connections of dsn's database.
func terminateListeners(t *testing.T, dsn string) {
	t.Helper()
	db := open(t, dsn)
	err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		var n int
		err := query.Of(tx).QueryRow(`SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
			WHERE datname = current_database() AND pid <> pg_backend_pid() AND query ILIKE 'LISTEN%'`).Scan(&n)
		if err == nil && n == 0 {
			t.Error("no LISTEN connection found to terminate")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBusContract(t *testing.T) { bustest.Run(t, busEnv()) }

// TestDegradedBusContract: the degraded bus over the PG bus keeps the same
// contract, so it is a valid second implementation to run consumers on.
func TestDegradedBusContract(t *testing.T) { bustest.Run(t, bustest.Degrade(t, busEnv())) }

// TestOwnHintIsDeliveredOnce (old: a process's Hint reaches its own
// subscribers at Publish, and its NOTIFY coming back is dropped by source):
// a Hint one bus publishes reaches that bus's subscriber once, and the
// peer's, once. The peer then publishes a marker; NOTIFYs reach a listener
// in the order they committed, so when the marker has come back to the
// first bus, an echo of its own Hint, had there been one, is already in.
func TestOwnHintIsDeliveredOnce(t *testing.T) {
	env := busEnv()
	a, b := env.Open(t, "a", false), env.Open(t, "a", false)
	own, peer := a.Subscribe(t.Context(), "own", "marker"), b.Subscribe(t.Context(), "own", "marker")
	// next takes Hints from ch until one of topic arrives, counting those of
	// count on the way.
	next := func(what string, ch <-chan store.Hint, topic, count string) (counted int) {
		t.Helper()
		for deadline := time.After(bustest.Wait); ; {
			select {
			case h, ok := <-ch:
				switch {
				case !ok:
					t.Fatalf("%s: subscription closed", what)
				case h.Topic == count:
					counted++
				}
				if h.Topic == topic {
					return counted
				}
			case <-deadline:
				t.Fatalf("%s: no %q Hint within %v", what, topic, bustest.Wait)
			}
		}
	}
	a.Publish([]store.Hint{{Topic: "own", Payload: []byte("once")}})
	next("peer", peer, "own", "")
	b.Publish([]store.Hint{{Topic: "marker"}})
	if n := next("publisher", own, "marker", "own"); n != 1 {
		t.Fatalf("the publisher's subscriber got its own Hint %d times, want once", n)
	}
}
