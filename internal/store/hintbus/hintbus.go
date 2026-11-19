// Package hintbus defines the transport that carries committed Hints
// between the processes of one store instance. A store provider takes a
// constructor of one bus per instance (pg.OpenWith, sqlite.OpenWith); left
// out, each provider uses its own. Only the store's providers, the
// composition root and test kits import this package (archtest rule 1):
// contexts reach Hints through store.Hints, whose Publish registers a Hint
// in a Tx, so a Hint never goes out before its commit.
package hintbus

import (
	"context"

	"github.com/mochyai/mochy/internal/store"
)

// Bus delivers the Hints the store hands it after commit. What a bus
// guarantees, and nothing more (the store/storetest/bustest suite):
//
//   - A Hint may be lost, merged with an equal one, repeated or late; a
//     subscriber of its topic, in this process or another of the same
//     instance, gets it or a Resync in its place within a bounded time,
//     far under a second.
//   - A subscriber whose buffer is full loses Hints and gets a Resync.
//   - After a subscription connection is lost and restored, every
//     subscriber gets a Resync.
//   - Close sends what is still queued for other processes before it
//     returns, then closes every subscription.
//   - A bus is scoped to its instance: no Hint reaches another instance.
//
// It does not promise one delivery per Hint, nor that a process skips the
// echo of its own Hints; a sender that dies between commit and send is
// made up by the store's liveness rule, not by the bus.
type Bus interface {
	// Publish hands committed Hints to the bus. It never blocks.
	Publish(hs []store.Hint)
	// Resync delivers a Resync to every subscriber of this process only.
	Resync()
	// Subscribe receives the instance's Hints of topics (every topic when
	// none) and every Resync. The channel closes when ctx ends or the bus
	// closes.
	Subscribe(ctx context.Context, topics ...string) <-chan store.Hint
	Close() error
}

// Instance is the store instance a bus serves.
type Instance struct {
	// ID names the instance: the same in every process that opens it, and
	// different for every other instance, an isolated one included.
	ID string
	// Builtin starts the provider's own bus for the instance. A constructor
	// that wraps it closes it with its own bus.
	Builtin func(ctx context.Context) (Bus, error)
}

// New builds the bus of one instance. The provider calls it once per
// instance it opens, Isolate included; the DB of that instance closes the
// bus, and closes it on a failed Open too.
type New func(ctx context.Context, in Instance) (Bus, error)

// Deliver offers h to a subscriber's buffered channel without blocking.
// The last free slot is kept for a Resync: a Hint that finds only that slot
// becomes one, so a subscriber that fell behind loses Hints but always
// learns it did and re-reads. The caller serializes Deliver per channel.
func Deliver(ch chan store.Hint, h store.Hint) {
	switch free := cap(ch) - len(ch); {
	case free > 1:
		ch <- h
	case free == 1:
		ch <- store.Hint{Topic: store.ResyncTopic}
	}
}
