// Package data stores memory's switch, v2 lightweight state tables, optional
// BLOB vectors, and Release 1 legacy compatibility queries on the store seam,
// publishing the account-pref-changed Hint with each switch change. Its SQL is
// written once and runs unchanged on both engines; only the migrations differ.
package data

import (
	"embed"
	"fmt"
	"io/fs"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/store"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the memory tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "memory", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// HintTopic is the payload topic of memory's switch: a reader of it re-reads
// memory settings.
const HintTopic = "memory"

func publish(h store.Hints, tx store.Tx, o kernel.OwnerID) error {
	b, err := actdomain.PrefHint{Owner: o, Topic: HintTopic}.Encode()
	if err != nil {
		return err
	}
	if err := h.Publish(tx, actdomain.PrefTopic, b); err != nil {
		return fmt.Errorf("memory: publish pref hint: %w", err)
	}
	return nil
}

// Binder returns the app.Binder of db: the repositories bound to one
// transaction, whose Hints go out after commit.
func Binder(db store.DB) app.Binder {
	return func(tx store.Tx) app.Repos {
		return app.Repos{
			Settings: settings{tx: tx, hints: db.Hints()},
			State:    state{tx: tx, engine: db.Engine()},
			V2:       NewV2Store(tx, db.Engine()),
		}
	}
}

// ReadBinder returns the app.ReadBinder of db for read-only snapshot queries.
func ReadBinder(db store.DB) app.ReadBinder {
	return func(sn store.Snapshot) app.V2ReadRepo {
		return NewV2ReadStore(sn, db.Engine())
	}
}
