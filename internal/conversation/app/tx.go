package app

import (
	"context"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Transactor opens a standalone command's own Tx; store.DB is one.
type Transactor interface {
	InTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error, opts ...store.TxOption) error
}

// Binder returns the Repos of tx, publishing to facts; the data layer's
// Store.Bind is one (D-r3-3).
type Binder func(tx store.Tx, facts FactSink) Repos

// Deps are what the standalone commands (title, pin, delete, import) open
// their own Tx with: each Tx binds conversation's Repos to it, publishes
// to the Tx's Listing and flushes the list last (D-r3-14).
type Deps struct {
	Tx       Transactor
	Bind     Binder
	Activity actapp.Binder
	Clock    kernel.Clock
	// stamp and spawn are set only by a restore: the time its Tx lists
	// what it writes at, and the sub-agent tree's root's origin.
	stamp time.Time
	spawn *actdomain.Spawn
}

// restoring is d listing at stamp, a delegated root as spawned from s.
func (d Deps) restoring(stamp time.Time, s *actdomain.Spawn) Deps {
	d.stamp, d.spawn = stamp, s
	return d
}

// inTx runs fn in one new Tx; it never retries.
func (d Deps) inTx(ctx context.Context, fn func(Repos) error) error {
	return d.inTxListing(ctx, func(r Repos, _ *actapp.Listing) error { return fn(r) })
}

// inTxListing runs fn in one new Tx with the Tx's activity Listing.
func (d Deps) inTxListing(ctx context.Context, fn func(Repos, *actapp.Listing) error) error {
	return d.Tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		l := d.Activity.Begin(tx)
		listed := Listed{List: l, Clock: d.Clock, Stamp: d.stamp}
		if d.spawn != nil {
			listed.Spawn = func(context.Context) (*actdomain.Spawn, error) { return d.spawn, nil }
		}
		if err := fn(d.Bind(tx, listed), l); err != nil {
			return err
		}
		return l.Flush(ctx)
	})
}
