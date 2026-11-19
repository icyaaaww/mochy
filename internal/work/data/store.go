// Package data implements the work port Items on the store seam and the
// migrations. Other contexts reach Items' in-Tx commands through
// work/app.Queue. Its SQL is written once; engine differences go through
// query.Pick.
package data

import (
	"context"
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the work tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "work", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// Options wire the kinds and hooks the host registers.
type Options struct {
	Kinds app.KindLookup
	// Hooks run on the ends work makes itself (AttemptEnded.ByWork), and on
	// every end of a kind without an Own entry.
	Hooks []app.AttemptEndHook
	// Own is a kind's own attempt end: it replaces Hooks on the ends the
	// kind's handler returned, so that owner's reactions are its own
	// composition, not work's hook chain (D-r1-5).
	Own      map[domain.KindName]app.AttemptEndHook
	Terminal map[domain.KindName]app.TerminalHook
}

// Store implements app.Items.
type Store struct {
	db   store.DB
	opts Options
}

var _ app.Items = (*Store)(nil)

// New returns the work store on db.
func New(db store.DB, opts Options) *Store {
	return &Store{db: db, opts: opts}
}

// attemptTable is the attempt log.
const attemptTable = "work_attempts"

func (s *Store) inTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return s.db.InTx(ctx, fn)
}

func (s *Store) read(ctx context.Context, fn func(h store.Snapshot) error) error {
	return s.db.Read(ctx, func(_ context.Context, h store.Snapshot) error { return fn(h) })
}

// forUpdate locks the selected item rows on PG; SQLite has one writer.
func (s *Store) forUpdate() string { return query.Pick(s.db.Engine(), " FOR UPDATE", "") }

// inJSON is a subquery of the strings in the next argument, a JSON array.
func (s *Store) inJSON() string {
	return query.Pick(s.db.Engine(),
		"(SELECT jsonb_array_elements_text(CAST(? AS jsonb)))",
		"(SELECT value FROM json_each(?))")
}
