package matrix

import (
	"context"
	stdsql "database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/sqlite"
)

// Main runs a test binary's tests with Storage (so Run, One and Fresh)
// copying, per engine, admin DSN and migration set, one migrated template instead of
// migrating each case from scratch, and removes the templates when the tests have ended,
// failed or not:
//
//	func TestMain(m *testing.M) { os.Exit(matrix.Main(m)) }
//
// Without it every case migrates. A binary killed, panicking or timing
// out before Main returns leaves its templates behind, as it leaves the
// databases of its running cases.
func Main(m *testing.M) int {
	templates.on = true
	code := m.Run()
	if err := templates.remove(); err != nil {
		fmt.Fprintf(os.Stderr, "matrix: remove templates: %v\n", err)
		code = max(code, 1)
	}
	return code
}

var templates = &templateSet{byKey: map[templateKey]*template{}}

type templateKey struct {
	admin, migrations string
}

type templateSet struct {
	on    bool // set by Main before any test runs
	mu    sync.Mutex
	byKey map[templateKey]*template
}

// template is one migrated instance that copies start from: its parent and
// the isolated instance isolationID, each retired and with no liveness
// rows, so a copy opens as a never-opened instance migrated by migs would.
type template struct {
	once  sync.Once
	e     store.Engine
	admin pgAdmin // PG only
	ref   string  // SQLite: state directory; PG: database name
	err   error
}

// templateOf returns the template of migs on engine e, built on first use.
// admin is the PG admin DSN, unused on SQLite.
func (s *templateSet) templateOf(e store.Engine, admin string, migs []store.Migrations) (*template, error) {
	ledger, err := migrationsKey(e, migs)
	if err != nil {
		return nil, err
	}
	key := templateKey{admin, ledger}
	s.mu.Lock()
	tp, ok := s.byKey[key]
	if !ok {
		tp = &template{e: e, admin: pgAdmin{dsn: admin}}
		s.byKey[key] = tp
	}
	s.mu.Unlock()
	tp.once.Do(func() { tp.err = tp.build(migs) })
	return tp, tp.err
}

// migrationsKey names a migration set by what the ledger records of it:
// component, version and checksum, in order. Two sets with one key migrate
// to the same schema.
func migrationsKey(e store.Engine, migs []store.Migrations) (string, error) {
	var b strings.Builder
	b.WriteString(string(e))
	for _, m := range migs {
		known, err := domain.ParseMigrations(e, m.FS(e))
		if err != nil {
			return "", fmt.Errorf("%s migrations: %w", m.Component, err)
		}
		fmt.Fprintf(&b, "|%s", m.Component)
		for _, k := range known {
			fmt.Fprintf(&b, ":%d=%s", k.Version, k.Checksum)
		}
	}
	return b.String(), nil
}

// build migrates the template. ref is set as soon as the storage exists,
// so remove finds a half-built template too.
func (tp *template) build(migs []store.Migrations) error {
	ctx := context.Background()
	if tp.e == store.EngineSQLite {
		dir, err := os.MkdirTemp("", "mochy-matrix-")
		if err != nil {
			return err
		}
		tp.ref = dir
		return migrateTemplate(ctx, "sqlite:"+dir, sqlite.Open, migs)
	}
	name := "mochy_tmpl_" + randHex(8)
	dsn, err := pg.On(tp.admin.dsn, name)
	if err != nil {
		return err
	}
	cfg, err := pgx.ParseConfig(tp.admin.dsn)
	if err != nil {
		return err
	}
	// Check even recently used idle connections before sending non-replayable DDL.
	tp.admin.pool = stdlib.OpenDB(*cfg, stdlib.OptionShouldPing(func(context.Context, stdlib.ShouldPingParams) bool {
		return true
	}))
	tp.admin.pool.SetMaxIdleConns(1)
	if err := createDatabase(ctx, tp.admin, name, ""); err != nil {
		return errors.Join(err, tp.admin.pool.Close())
	}
	tp.ref = name
	if err := migrateTemplate(ctx, dsn, pg.Open, migs); err != nil {
		return err
	}
	return waitIdle(ctx, tp.admin.pool, name)
}

// migrateTemplate opens dsn and isolationID migrated, then forgets and
// closes both.
func migrateTemplate(ctx context.Context, dsn string, open openFunc, migs []store.Migrations) error {
	parent, err := open(ctx, dsn, migs)
	if err != nil {
		return err
	}
	iso, _, err := parent.Isolate(ctx, isolationID)
	if err != nil {
		return errors.Join(err, parent.Close())
	}
	err = errors.Join(forget(ctx, iso), forget(ctx, parent))
	return errors.Join(err, iso.Close(), parent.Close())
}

// forget retires db's identity, so its renewal timer cannot register it
// again, then deletes the liveness rows: a retired row stays, marked dead,
// where a fresh instance has none.
func forget(ctx context.Context, db store.DB) error {
	if err := db.Process().Retire(ctx); err != nil {
		return err
	}
	return db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec(`DELETE FROM store_processes`)
		return err
	})
}

// waitIdle waits for the backends of database name to exit: closing a
// pool does not wait for them, and CREATE DATABASE ... TEMPLATE refuses a
// template other sessions are connected to (SQLSTATE 55006).
func waitIdle(ctx context.Context, db *stdsql.DB, name string) error {
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = $1`, name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("template %s still has %d sessions", name, n)
		}
	}
}

// copyTo makes the storage of one case from tp and returns its DSN. A PG
// copy is dropped when t ends; a SQLite copy lives in t's TempDir.
func (tp *template) copyTo(t *testing.T) string {
	t.Helper()
	if tp.e == store.EnginePG {
		return pgDatabase(t, tp.admin, tp.ref)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(tp.ref)); err != nil {
		t.Fatalf("copy template: %v", err)
	}
	return "sqlite:" + dir
}

// remove deletes every template built so far.
func (s *templateSet) remove() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for _, tp := range s.byKey {
		switch {
		case tp.ref == "":
		case tp.e == store.EngineSQLite:
			errs = append(errs, os.RemoveAll(tp.ref))
		default:
			errs = append(errs, dropDatabase(context.Background(), tp.admin, tp.ref), tp.admin.pool.Close())
		}
	}
	clear(s.byKey)
	return errors.Join(errs...)
}

// Only a template owns a pool. Standalone databases still open and close
// one admin connection per statement.
type pgAdmin struct {
	dsn  string
	pool *stdsql.DB
}

func createDatabase(ctx context.Context, admin pgAdmin, name, template string) error {
	stmt := "CREATE DATABASE " + pgx.Identifier{name}.Sanitize()
	if template != "" {
		stmt += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	return admin.exec(ctx, stmt)
}

func dropDatabase(ctx context.Context, admin pgAdmin, name string) error {
	return admin.exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
}

func (admin pgAdmin) exec(ctx context.Context, stmt string) error {
	if admin.pool != nil {
		_, err := admin.pool.ExecContext(ctx, stmt)
		return err
	}
	db, err := stdsql.Open("pgx", admin.dsn)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, stmt)
	return errors.Join(err, db.Close())
}
