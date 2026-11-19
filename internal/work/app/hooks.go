package app

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// AttemptEndHook runs in the Tx that ends an attempt with a lease on the
// item's FenceKey valid in that Tx: the attempt's own on an end, the
// taker's on a takeover, whose Tx already moved the key past the ended
// attempt. ev.Lease is always the ended attempt's.
type AttemptEndHook func(ctx context.Context, tx store.Tx, ev domain.AttemptEnded, lease kernel.LeaseRef) error

// Chain runs hooks in order as one hook, stopping at the first error; a
// kind's Own entry is the chain of the hooks its owner's end calls.
func Chain(hooks ...AttemptEndHook) AttemptEndHook {
	return func(ctx context.Context, tx store.Tx, ev domain.AttemptEnded, lease kernel.LeaseRef) error {
		for _, h := range hooks {
			if err := h(ctx, tx, ev, lease); err != nil {
				return err
			}
		}
		return nil
	}
}

// TerminalHook runs in the Tx that moves an item to Dead or Cancelled, with
// a LeaseRef on its FenceKey valid in that Tx. Succeeded does not run it.
type TerminalHook func(ctx context.Context, tx store.Tx, it domain.Item, ev domain.ItemTerminated, lease kernel.LeaseRef) error
