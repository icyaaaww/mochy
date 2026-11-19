package app

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/domain"
)

func migFS(files ...string) fstest.MapFS {
	fs := fstest.MapFS{}
	for _, f := range files {
		fs[f] = &fstest.MapFile{Data: []byte("-- " + f)}
	}
	return fs
}

func comp(name string, files ...string) store.Migrations {
	return store.Migrations{Component: name, PG: migFS(files...), SQLite: migFS(files...)}
}

// TestBootstrapMigrates: pending migrations run in order under the lock,
// each with its ledger row; a second Bootstrap applies nothing.
func TestBootstrapMigrates(t *testing.T) {
	migs := []store.Migrations{comp("a", "0001_x.sql", "0002_y.sql"), comp("b", "0001_z.sql")}
	f := newFixture(t, store.EngineSQLite, migs...)
	if !slices.Equal(f.engine.sqls, []string{"-- 0001_x.sql", "-- 0002_y.sql", "-- 0001_z.sql"}) {
		t.Fatalf("executed %v", f.engine.sqls)
	}
	if len(f.ledger.applied["a"]) != 2 || len(f.ledger.applied["b"]) != 1 || f.lock.held != 0 {
		t.Fatalf("ledger %v, lock held %d", f.ledger.applied, f.lock.held)
	}
	f.engine.sqls = nil
	if _, err := Bootstrap(context.Background(), f.ports(), migs, testConfig); err != nil || len(f.engine.sqls) != 0 {
		t.Fatalf("second Bootstrap = %v, executed %v", err, f.engine.sqls)
	}
	more := []store.Migrations{comp("a", "0001_x.sql", "0002_y.sql", "0003_w.sql")}
	if _, err := Bootstrap(context.Background(), f.ports(), more, testConfig); err != nil || !slices.Equal(f.engine.sqls, []string{"-- 0003_w.sql"}) {
		t.Fatalf("next version: %v, executed %v", err, f.engine.sqls)
	}
}

// A database a newer binary migrated opens under the older one: it runs
// none of its migrations and the DB lists the component as ahead, while
// a component level with the binary is not listed.
func TestBootstrapReportsSchemaAhead(t *testing.T) {
	newer := []store.Migrations{comp("a", "0001_x.sql", "0002_y.sql", "0003_w.sql"), comp("b", "0001_z.sql")}
	f := newFixture(t, store.EngineSQLite, newer...)
	if db, err := Bootstrap(context.Background(), f.ports(), newer, testConfig); err != nil || len(db.SchemaAhead()) != 0 {
		t.Fatalf("same binary: %v, ahead %+v", err, db.SchemaAhead())
	}
	f.engine.sqls = nil
	older := []store.Migrations{comp("a", "0001_x.sql"), comp("b", "0001_z.sql")}
	db, err := Bootstrap(context.Background(), f.ports(), older, testConfig)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.SchemaAhead{{Component: "a", Applied: 3, Known: 1}}
	if got := db.SchemaAhead(); !slices.Equal(got, want) || len(f.engine.sqls) != 0 {
		t.Fatalf("older binary: ahead %+v, executed %v; want %+v and nothing", got, f.engine.sqls, want)
	}
}

func TestBootstrapRejects(t *testing.T) {
	tests := []struct {
		name    string
		applied []domain.AppliedMigration
		migs    []store.Migrations
		cfg     Config
		wantErr error
	}{
		{name: "gap in catalog", migs: []store.Migrations{comp("a", "0001_x.sql", "0003_y.sql")}, cfg: testConfig, wantErr: store.ErrMigrationGap},
		{name: "checksum changed", applied: []domain.AppliedMigration{{Version: 1, Checksum: "old"}}, migs: []store.Migrations{comp("a", "0001_x.sql")}, cfg: testConfig, wantErr: store.ErrMigrationChecksum},
		{name: "no tx bound", cfg: Config{}},
		{name: "tx bound not under TTL/3", cfg: Config{MaxTxDuration: 20 * time.Minute, LivenessTTL: time.Hour}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, store.EngineSQLite)
			f.ledger.applied["a"] = tt.applied
			_, err := Bootstrap(context.Background(), f.ports(), tt.migs, tt.cfg)
			if err == nil || (tt.wantErr != nil && !errors.Is(err, tt.wantErr)) {
				t.Fatalf("Bootstrap = %v, want %v", err, tt.wantErr)
			}
			if f.lock.held != 0 {
				t.Error("migration lock not released")
			}
		})
	}
}
