package app

import (
	"context"
	"errors"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/store"
)

// Transactor opens a standalone command's own Tx; store.DB is one.
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// Binder returns the Repos of tx, publishing to facts; the data layer's
// Store.Bind is one (D-r3-3).
type Binder func(tx store.Tx, facts FactSink) Repos

// Deps are what the standalone commands and jobs open their own Tx with:
// each Tx binds inbox's Repos to it, publishes to the Tx's Listing and
// flushes the list last (D-r3-14). Fragments that join another context's
// Tx never use it.
type Deps struct {
	Tx       Transactor
	Bind     Binder
	Activity actapp.Binder
}

// inTx runs fn in one new Tx. On store.ErrVersionConflict it runs once
// more in a new Tx, then returns the error as is.
func (d Deps) inTx(ctx context.Context, fn func(Repos) error) error {
	run := func() error {
		return d.Tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			l := d.Activity.Begin(tx)
			if err := fn(d.Bind(tx, Listed{List: l})); err != nil {
				return err
			}
			return l.Flush(ctx)
		})
	}
	err := run()
	if errors.Is(err, store.ErrVersionConflict) {
		err = run()
	}
	return err
}
