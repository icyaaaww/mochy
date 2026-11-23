// Package data stores the environment context's branch rows and the
// registry of applied mount approvals on the store seam. Its SQL is written
// once and runs unchanged on both engines; only the migrations differ.
package data

import (
	"context"
	"embed"
	"io/fs"

	"github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the environment tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "environment", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// Bind returns the repositories bound to tx, a transaction another context
// opened, such as run's admission Tx.
func Bind(tx store.Tx) app.Repos {
	q := func(_ context.Context, fn func(query.Q) error) error { return fn(query.Of(tx)) }
	return app.Repos{Branches: branches{read: q, write: q}, Trees: trees{read: q, write: q}, Defaults: defaults{read: q, write: q}}
}

// New returns repositories that run each call in a transaction of its own:
// reads in a snapshot, writes in InTx. Called with a ctx that already
// carries a transaction they fail with store.ErrNestedTx.
func New(db store.DB) app.Repos {
	read := func(ctx context.Context, fn func(query.Q) error) error {
		return db.Read(ctx, func(_ context.Context, rh store.Snapshot) error {
			q := query.Of(rh)
			return fn(q)
		})
	}
	write := func(ctx context.Context, fn func(query.Q) error) error {
		return db.InTx(ctx, func(_ context.Context, tx store.Tx) error { return fn(query.Of(tx)) })
	}
	return app.Repos{Branches: branches{read: read, write: write}, Trees: trees{read: read, write: write},
		Defaults: defaults{read: read, write: write}}
}

// InheritFocus is the admission write run composes into every admission
// Tx: it creates child's row from parent's (focus and mounts copied), or a
// fresh root row when parent is empty. An existing child row is kept.
func InheritFocus(ctx context.Context, tx store.Tx, owner kernel.OwnerID, tree kernel.TreeID, parent, child kernel.BranchID) error {
	return app.InheritFocus(ctx, Bind(tx).Branches, owner, tree, parent, child)
}
