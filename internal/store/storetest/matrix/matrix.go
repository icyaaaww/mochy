// Package matrix runs repository tests on both engines. It links both
// providers, so only tests import it.
package matrix

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // the "pgx" database/sql driver for the admin connection

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/app"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/store/storetest"
)

// DSNEnv names the admin DSN of the PG test server. Unset, the PG side
// skips, unless RequirePGEnv is set to 1.
const DSNEnv = "TEST_DATABASE_DSN"

// RequirePGEnv, set to 1, turns a missing DSNEnv into a failure: a run
// that must prove the PG side (make verify with a DSN, CI) cannot report
// a skipped PG side as passing.
const RequirePGEnv = "MOCHY_REQUIRE_PG"

// AdminDSN returns DSNEnv. When it is unset, it fails t if RequirePGEnv is
// 1 and skips t otherwise. Every PG test decides through it.
func AdminDSN(t testing.TB) string {
	t.Helper()
	admin := os.Getenv(DSNEnv)
	if admin == "" {
		if os.Getenv(RequirePGEnv) == "1" {
			t.Fatalf("%s is not set and %s=1", DSNEnv, RequirePGEnv)
		}
		t.Skipf("%s is not set", DSNEnv)
	}
	return admin
}

// KillListeners ends every LISTEN connection on dsn's database, as a
// dropped connection does: a process that loses its listener polls
// everything once when it subscribes again.
func KillListeners(t testing.TB, dsn string) {
	t.Helper()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	err = db.QueryRow(`SELECT count(pg_terminate_backend(pid)) FROM pg_stat_activity
		WHERE datname = current_database() AND pid <> pg_backend_pid() AND query ILIKE 'LISTEN%'`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no LISTEN connection found to kill")
	}
}

// Option changes how Run, One, Fresh and Reopen open their stores.
type Option func(*options)

type options struct {
	newBus hintbus.New
	wraps  []func(app.Engine) app.Engine
}

// HintBus opens every instance with the bus newBus builds for it, as
// pg.OpenWith and sqlite.OpenWith do.
func HintBus(newBus hintbus.New) Option { return func(o *options) { o.newBus = newBus } }

// Wrap opens every instance, isolated ones included, over the engine wrap
// returns: the test hooks of storetest (CommitFault, Redos, LockWaits) are
// such wrappers. Wraps apply in the order given, the first innermost, so
//
//	matrix.Run(t, migs, fn, matrix.Wrap(redos.Wrap), matrix.Fault(f))
//
// counts real redos only and not f's injected faults.
func Wrap(wrap func(app.Engine) app.Engine) Option {
	return func(o *options) { o.wraps = append(o.wraps, wrap) }
}

// Fault is Wrap(f.Wrap): the test can make a COMMIT fail the way a real
// one does (storetest.CommitFault). One f serves both engines' runs.
func Fault(f *storetest.CommitFault) Option { return Wrap(f.Wrap) }

func optionsOf(opts []Option) options {
	var o options
	for _, f := range opts {
		f(&o)
	}
	return o
}

// OpenWith is engine e's Open with newBus; nil is the provider's own bus.
func OpenWith(e store.Engine, newBus hintbus.New) func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error) {
	return options{newBus: newBus}.open(e)
}

// open is engine e's Open with o's bus and wraps.
func (o options) open(e store.Engine) openFunc {
	var wrap func(app.Engine) app.Engine
	if len(o.wraps) > 0 {
		wraps := o.wraps
		wrap = func(eng app.Engine) app.Engine {
			for _, w := range wraps {
				eng = w(eng)
			}
			return eng
		}
	}
	if e == store.EnginePG {
		return pg.OpenWrapped(o.newBus, wrap)
	}
	return sqlite.OpenWrapped(o.newBus, wrap)
}

// Run runs fn on a migrated isolated instance of each engine: SQLite in a
// temporary state directory and PG in a database of its own, dropped at the
// end. Under Main both start as copies of a template migrated once per
// binary.
func Run(t *testing.T, migs []store.Migrations, fn func(t *testing.T, db store.DB), opts ...Option) {
	o := optionsOf(opts)
	t.Run("sqlite", func(t *testing.T) {
		run(t, Storage(t, store.EngineSQLite, migs), o.open(store.EngineSQLite), migs, fn)
	})
	t.Run("pg", func(t *testing.T) {
		run(t, Storage(t, store.EnginePG, migs), o.open(store.EnginePG), migs, fn)
	})
}

// OneEngine selects the single engine for One and FreshOne: PG when DSNEnv is
// set or RequirePGEnv is 1 (so RequirePGEnv without DSNEnv fails through
// AdminDSN rather than falling back to SQLite), SQLite otherwise.
func OneEngine() store.Engine {
	if os.Getenv(DSNEnv) != "" || os.Getenv(RequirePGEnv) == "1" {
		return store.EnginePG
	}
	return store.EngineSQLite
}

// One runs fn on a migrated isolated instance of OneEngine. Under Main the
// chosen engine starts as a copy of its migrated template.
func One(t *testing.T, migs []store.Migrations, fn func(t *testing.T, db store.DB), opts ...Option) {
	t.Helper()
	o := optionsOf(opts)
	e := OneEngine()
	t.Run(string(e), func(t *testing.T) {
		run(t, Storage(t, e, migs), o.open(e), migs, fn)
	})
}

// isolationID is the instance Run gives fn. Every case has storage of its
// own, so one id serves all, and a template holds it migrated.
const isolationID = store.IsolationID("matrix")

// Storage returns the DSN of new storage of engine e for t: under Main a
// copy of the template of migs, which opens as never-opened storage
// migrated by migs would; otherwise an empty one that open migrates. A PG
// database is dropped when t ends; without DSNEnv it skips or fails t as
// AdminDSN does.
func Storage(t *testing.T, e store.Engine, migs []store.Migrations) string {
	t.Helper()
	var admin string
	if e == store.EnginePG {
		admin = AdminDSN(t)
	}
	if !templates.on {
		if e == store.EnginePG {
			return pgDatabase(t, admin, "")
		}
		return "sqlite:" + t.TempDir()
	}
	tp, err := templates.templateOf(e, admin, migs)
	if err != nil {
		t.Fatalf("matrix template: %v", err)
	}
	return tp.copyTo(t)
}

// Fresh runs fn once per engine with fresh, which opens a new migrated
// instance of that engine (Storage) for each call, closed when its t ends.
// Tests whose ids are global take one instance per case this way.
func Fresh(t *testing.T, migs []store.Migrations, fn func(t *testing.T, fresh func(t *testing.T) store.DB), opts ...Option) {
	o := optionsOf(opts)
	for _, e := range []store.Engine{store.EngineSQLite, store.EnginePG} {
		open := o.open(e)
		t.Run(string(e), func(t *testing.T) {
			fn(t, func(t *testing.T) store.DB { return openFresh(t, Storage(t, e, migs), open, migs) })
		})
	}
}

// FreshOne runs fn on OneEngine with fresh, which opens a new migrated
// instance of that engine (Storage) for each call, closed when its t ends.
func FreshOne(t *testing.T, migs []store.Migrations, fn func(t *testing.T, fresh func(t *testing.T) store.DB), opts ...Option) {
	t.Helper()
	o := optionsOf(opts)
	e := OneEngine()
	open := o.open(e)
	t.Run(string(e), func(t *testing.T) {
		if e == store.EnginePG {
			AdminDSN(t)
		}
		fn(t, func(t *testing.T) store.DB { return openFresh(t, Storage(t, e, migs), open, migs) })
	})
}

// Reopen runs fn once per engine with open, which opens the same storage
// on every call: a temporary state directory on SQLite, one database of
// its own on PG. query (k=v&...) is added to the DSN. Each DB is closed
// when its t ends; a test closes one itself to restart the process.
func Reopen(t *testing.T, migs []store.Migrations, query string, fn func(t *testing.T, open func(t *testing.T) store.DB), opts ...Option) {
	o := optionsOf(opts)
	t.Run("sqlite", func(t *testing.T) {
		dsn := "sqlite:" + t.TempDir() + "?" + query
		open := o.open(store.EngineSQLite)
		fn(t, func(t *testing.T) store.DB { return openFresh(t, dsn, open, migs) })
	})
	t.Run("pg", func(t *testing.T) {
		dsn := PGDatabase(t) + "&" + query
		open := o.open(store.EnginePG)
		fn(t, func(t *testing.T) store.DB { return openFresh(t, dsn, open, migs) })
	})
}

func openFresh(t *testing.T, dsn string, open openFunc, migs []store.Migrations) store.DB {
	t.Helper()
	db, err := open(t.Context(), dsn, migs)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return db
}

type openFunc func(ctx context.Context, dsn string, migs []store.Migrations) (store.DB, error)

func run(t *testing.T, dsn string, open openFunc, migs []store.Migrations, fn func(*testing.T, store.DB)) {
	parent, err := open(t.Context(), dsn, migs)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if err := parent.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	iso, cleanup, err := parent.Isolate(t.Context(), isolationID)
	if err != nil {
		t.Fatalf("isolate: %v", err)
	}
	t.Cleanup(cleanup)
	fn(t, iso)
}

// PGDatabase creates a database named mochy_t_<random> on the server of
// DSNEnv and returns its DSN; the database is dropped when t ends. Without
// DSNEnv it skips or fails t as AdminDSN does.
func PGDatabase(t *testing.T) string {
	t.Helper()
	return pgDatabase(t, AdminDSN(t), "")
}

// pgDatabase is PGDatabase on admin, copied from template unless it is "".
func pgDatabase(t *testing.T, admin, template string) string {
	t.Helper()
	name := "mochy_t_" + randHex(8)
	dsn, err := pg.On(admin, name)
	if err != nil {
		t.Fatalf("%s: %v", DSNEnv, err)
	}
	if err := createDatabase(t.Context(), admin, name, template); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	t.Cleanup(func() {
		if err := dropDatabase(context.Background(), admin, name); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	return dsn
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
