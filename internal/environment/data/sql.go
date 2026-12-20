// Package data stores the environment context's branch rows and the
// registry of applied mount approvals on the store seam. Its SQL is written
// once and runs unchanged on both engines; only the migrations differ.
package data

import (
	"context"
	"embed"
	"errors"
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

// Binder returns an app.Binder that binds repositories to a transaction with
// db's SQL engine and hint bus so PG-specific row locks (FOR SHARE) and
// cross-process branch invalidation hints activate on PostgreSQL and SQLite.
func Binder(db store.DB) app.Binder {
	engine := db.Engine()
	hints := db.Hints()
	return func(tx store.Tx) app.Repos {
		return bind(tx, engine, hints)
	}
}

// ReadBinder returns an app.ReadBinder that binds read-only repositories to a
// shared store.Snapshot so callers can read branch/default state without
// opening a nested transaction.
func ReadBinder(db store.DB) app.ReadBinder {
	engine := db.Engine()
	errReadOnly := errors.New("environment: write on read snapshot")
	noWrite := func(_ context.Context, _ func(query.Q) error) error { return errReadOnly }
	noWriteTx := func(_ context.Context, _ func(store.Tx) error) error { return errReadOnly }
	return func(sn store.Snapshot) app.Repos {
		q := func(_ context.Context, fn func(query.Q) error) error { return fn(query.Of(sn)) }
		return app.Repos{
			Branches: branches{read: q, writeTx: noWriteTx, engine: engine},
			Trees:    trees{read: q, write: noWrite},
			Defaults: defaults{read: q, write: noWrite},
		}
	}
}

func bind(tx store.Tx, engine store.Engine, hints store.Hints) app.Repos {
	q := func(_ context.Context, fn func(query.Q) error) error { return fn(query.Of(tx)) }
	wt := func(_ context.Context, fn func(store.Tx) error) error { return fn(tx) }
	return app.Repos{
		Branches: branches{read: q, writeTx: wt, engine: engine, hints: hints},
		Trees:    trees{read: q, write: q},
		Defaults: defaults{read: q, write: q},
	}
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
	writeTx := func(ctx context.Context, fn func(store.Tx) error) error {
		return db.InTx(ctx, func(_ context.Context, tx store.Tx) error { return fn(tx) })
	}
	return app.Repos{
		Branches: branches{read: read, writeTx: writeTx, engine: db.Engine(), hints: db.Hints()},
		Trees:    trees{read: read, write: write},
		Defaults: defaults{read: read, write: write},
	}
}

// InheritFocus is the admission write run composes into every admission
// Tx: it creates child's row from parent's (focus and mounts copied), or a
// fresh root row when parent is empty. An existing child row is kept.
func InheritFocus(ctx context.Context, tx store.Tx, owner kernel.OwnerID, tree kernel.TreeID, parent, child kernel.BranchID) error {
	_, err := app.InheritFocus(ctx, bind(tx, store.EngineSQLite, nil).Branches, owner, tree, parent, child)
	return err
}
