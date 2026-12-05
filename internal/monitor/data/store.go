// Package data stores monitors on the store seam. Its SQL is written once
// and runs unchanged on both engines; only the migrations differ.
package data

import (
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/store"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the monitor table, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "monitor", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// Bind returns the monitors table bound to tx; it is an app.Binder.
func Bind(tx store.Tx) app.Repo { return monitors{h: tx} }

// ReadBind returns the monitors table's reads on the snapshot h; it is an
// app.ReadBinder.
func ReadBind(h store.Snapshot) app.Reads { return monitors{h: h} }

var (
	_ app.Binder     = Bind
	_ app.ReadBinder = ReadBind
)
