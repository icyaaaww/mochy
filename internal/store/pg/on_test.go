package pg_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/hintbus"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
)

// Port of the old conf TestDatabaseOn: On names another database on the
// DSN's server and keeps every other setting; a dbname parameter, which
// outranks the path, is replaced. The old keyword-form cases are not
// ported: a DSN reaches store/pg only as a postgres:// URL (host
// ParseEngine), so a keyword DSN is refused instead.
func TestOn(t *testing.T) {
	for _, c := range []struct{ dsn, want string }{
		{"postgresql://e2e:e2e@127.0.0.1:55473/e2e?sslmode=disable", "postgresql://e2e:e2e@127.0.0.1:55473/e2e?dbname=t_1&sslmode=disable"},
		{"postgres://u@h/db?dbname=old", "postgres://u@h/db?dbname=t_1"},
	} {
		got, err := pg.On(c.dsn, "t_1")
		if err != nil || got != c.want {
			t.Errorf("On(%q) = %q, %v; want %q", c.dsn, got, err, c.want)
		}
	}
	// A name with quote and backslash reaches pgx unchanged.
	name := `a'b\c`
	got, err := pg.On("postgres://u@h/db?dbname=old", name)
	if err != nil {
		t.Fatal(err)
	}
	if pc, err := pgx.ParseConfig(got); err != nil || pc.Database != name {
		t.Errorf("On with %q = %q: pgx reads database %q, %v", name, got, pc.Database, err)
	}
	if _, err := pg.On("host=h user=u dbname=e2e", "t_1"); err == nil {
		t.Error("a keyword DSN was accepted")
	}
}

// Negative pool keys open, migrate and serve: no open limit, no expiry.
func TestOpenNegativePool(t *testing.T) {
	db := open(t, matrix.PGDatabase(t)+"&max_conns=-1&max_idle_conns=-1&max_conn_lifetime=-1s&max_conn_idle_time=-1s")
	mustTx(t, db, func(tx store.Tx) error {
		_, err := query.Of(tx).Exec(`SELECT 1`)
		return err
	})
}

// A short positive lifetime or idle time expires a connection and a
// negative one never does (database/sql's cleaner runs at most each
// second).
func TestPoolNegativeDurationsNeverExpire(t *testing.T) {
	admin := matrix.AdminDSN(t)
	open := func(d time.Duration) *sql.DB {
		db, err := pg.OpenPoolExpiring(admin, d)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := db.PingContext(t.Context()); err != nil {
			t.Fatal(err)
		}
		return db
	}
	closed := func(db *sql.DB) bool {
		st := db.Stats()
		return st.MaxLifetimeClosed+st.MaxIdleTimeClosed > 0
	}
	short := open(100 * time.Millisecond)
	start := time.Now()
	testkit.Eventually(t, "the short-lived pool's cleaner to close its connection", testkit.Patience, func() bool { return closed(short) })
	negative := open(-time.Second)
	// There is nothing to poll for an absence: the cleaner has run at least
	// once by the time the short pool saw it, so the negative pool, opened
	// after, gets the same time plus the cleaner's own period.
	<-time.After(time.Since(start) + time.Second)
	if closed(negative) {
		st := negative.Stats()
		t.Errorf("negative: closed %d by lifetime, %d by idle time; want none", st.MaxLifetimeClosed, st.MaxIdleTimeClosed)
	}
}

// TestOpenFailureIsNil: an Open that fails returns a nil store.DB, not a
// nil *DB inside a non-nil one, so a caller that releases what it got on
// failure (host's boot) does not call into it.
func TestOpenFailureIsNil(t *testing.T) {
	refused := errors.New("bus refused")
	newBus := func(context.Context, hintbus.Instance) (hintbus.Bus, error) { return nil, refused }
	db, err := pg.OpenWith(newBus)(t.Context(), matrix.PGDatabase(t), nil)
	if !errors.Is(err, refused) || db != nil {
		t.Fatalf("OpenWith = %#v, %v; want nil, the bus error", db, err)
	}
}
