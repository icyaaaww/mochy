// Package data stores usage records and their rollup views on the store
// seam. Its SQL is written once and runs unchanged on both engines.
package data

import (
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/usage/app"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the usage tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "usage", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// Store implements app.Views. Bind is the app.Binder.
type Store struct {
	db store.DB
	views
}

var (
	_ app.Binder = Bind
	_ app.Views  = (*Store)(nil)
)

func New(db store.DB) *Store {
	return &Store{db: db, views: views{db: db}}
}

// Bind returns the repositories bound to tx, a transaction another context
// opened, such as work's attempt-end Tx.
func Bind(tx store.Tx) app.Repos { return repos{tx: tx} }

type repos struct{ tx store.Tx }

func (r repos) Records() app.Records   { return records{q: query.Of(r.tx)} }
func (r repos) Rollups() app.Rollups   { return rollups{q: query.Of(r.tx)} }
func (r repos) Balances() app.Balances { return balances{q: query.Of(r.tx)} }
