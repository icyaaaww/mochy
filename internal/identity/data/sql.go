// Package data stores the identity context (account snapshots, the
// deployment's sessions and one-time login states) on the store seam. Its
// SQL is written once; engine differences stay in store. The
// identity_tickets table the previous release wrote is no longer read or
// written; it is dropped a release later.
package data

import (
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/store"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the identity tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "identity", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}
