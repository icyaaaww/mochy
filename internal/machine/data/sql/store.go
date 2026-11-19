// Package sql stores the machine context (machines, pairings, calls and
// their body logs) on the store seam. Its SQL is written once; engine
// differences stay in store.
package sql

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/store"
)

//go:embed migrations
var migrationFiles embed.FS

// Migrations returns the machine tables, one directory per engine.
func Migrations() store.Migrations {
	return store.Migrations{Component: "machine", PG: sub("migrations/pg"), SQLite: sub("migrations/sqlite")}
}

func sub(dir string) fs.FS {
	f, err := fs.Sub(migrationFiles, dir)
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	return f
}

// bodyTable is the store log holding call bodies, one stream per call.
const bodyTable = "machine_bodies"

// Store implements app.Reader and app.Wakeups for one server process; its
// Bind is the app.Binder. The leases it takes are held by the store's
// process identity.
type Store struct {
	db store.DB
	reader
}

var (
	_ app.Binder  = (*Store)(nil).Bind
	_ app.Reader  = (*Store)(nil)
	_ app.Wakeups = (*Store)(nil)
)

func New(db store.DB) *Store {
	s := &Store{db: db}
	s.reader = reader{db: db, run: func(ctx context.Context, fn func(store.Snapshot) error) error {
		return db.Read(ctx, func(_ context.Context, rh store.Snapshot) error { return fn(rh) })
	}}
	return s
}

// Bind returns the Tx of stx; topics it emits become Hints published in
// stx, so they are delivered only after the commit.
func (s *Store) Bind(stx store.Tx) app.Tx {
	t := &tx{s: s, tx: stx}
	t.reader = reader{db: s.db, run: func(_ context.Context, f func(store.Snapshot) error) error { return f(stx) }}
	return t
}

// Subscribe turns the store's Hints on topic, and its resync, into a
// one-slot wake-up channel.
func (s *Store) Subscribe(ctx context.Context, topic string) (<-chan struct{}, func()) {
	ctx, cancel := context.WithCancel(ctx)
	hints := s.db.Hints().Subscribe(ctx, topic)
	wake := make(chan struct{}, 1)
	go func() {
		for range hints {
			select {
			case wake <- struct{}{}:
			default:
			}
		}
	}()
	return wake, cancel
}

// mapErr maps the store's soft results onto the app's errors.
func mapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("%w: %w", app.ErrNotFound, err)
	case errors.Is(err, store.ErrVersionConflict), errors.Is(err, store.ErrSeqConflict):
		return fmt.Errorf("%w: %w", app.ErrConflict, err)
	case errors.Is(err, store.ErrLeaseLost), errors.Is(err, store.ErrFenceMismatch):
		return fmt.Errorf("%w: %w", app.ErrLeaseLost, err)
	}
	return err
}
