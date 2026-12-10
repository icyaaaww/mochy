package app_test

import (
	"context"
	"testing"

	"github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

type sqlWorld struct {
	t         *testing.T
	db        store.DB
	read      *machinesql.Store
	open      func(*testing.T) store.DB
	processes int
}

// pgWorld is a world on one PG database that each Service opens its own
// pool on, as separate server processes do. Without a DSN it skips.
func pgWorld(t *testing.T) *world {
	t.Helper()
	migrations := []store.Migrations{machinesql.Migrations()}
	dsn := matrix.Storage(t, store.EnginePG, migrations)
	return newSQLWorld(t, func(t *testing.T) store.DB {
		db, err := pg.Open(t.Context(), dsn, migrations)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
		return db
	})
}

func newSQLWorld(t *testing.T, open func(*testing.T) store.DB) *world {
	db := open(t)
	return &world{t: t, clock: &clock{now: t0}, sql: &sqlWorld{t: t, db: db, read: machinesql.New(db), open: open}}
}

// wire points cfg at a database of its own on PG, as a separate server
// process has, and at the shared one on SQLite.
func (w *sqlWorld) wire(cfg *app.Config) {
	w.t.Helper()
	db := w.db
	if w.processes > 0 && db.Engine() == store.EnginePG {
		db = w.open(w.t)
	}
	w.processes++
	st := machinesql.New(db)
	cfg.Tx, cfg.Bind, cfg.Reader, cfg.Wakeups, cfg.Holds = db, st.Bind, st, st, db.Process()
}

func (w *sqlWorld) tx(fn func(app.Tx) error) {
	w.t.Helper()
	if err := w.db.InTx(w.t.Context(), func(_ context.Context, tx store.Tx) error { return fn(w.read.Bind(tx)) }); err != nil {
		w.t.Fatal(err)
	}
}

func (w *sqlWorld) bodyCount() int {
	w.t.Helper()
	var count int
	if err := w.db.Read(w.t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow("SELECT count(*) FROM machine_bodies").Scan(&count)
	}); err != nil {
		w.t.Fatal(err)
	}
	return count
}

func (w *sqlWorld) payloadIsNull(id domain.CallID) bool {
	w.t.Helper()
	var isNull bool
	if err := w.db.Read(w.t.Context(), func(_ context.Context, s store.Snapshot) error {
		return query.Of(s).QueryRow("SELECT op_payload IS NULL FROM machine_calls WHERE id = ?", string(id)).Scan(&isNull)
	}); err != nil {
		w.t.Fatal(err)
	}
	return isNull
}

// onEngines runs body in memory, then on SQLite and PG. A race rule is
// written once as a body, and its TestX is this one call.
func onEngines(t *testing.T, body func(*testing.T, *world)) {
	t.Run("mem", func(t *testing.T) { body(t, newWorld(t)) })
	matrix.Reopen(t, []store.Migrations{machinesql.Migrations()}, "", func(t *testing.T, open func(*testing.T) store.DB) {
		body(t, newSQLWorld(t, open))
	})
}
