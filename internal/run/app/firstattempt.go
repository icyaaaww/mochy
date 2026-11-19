package app

import (
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// FirstAttempt claims a new run's first attempt for this process in the
// admission's Tx and runs it once the Tx commits (work/app.ClaimLocal.In),
// so no other instance's ClaimLoop can claim it first.
type FirstAttempt interface {
	In(tx store.Tx, c workapp.LocalClaim) error
}

// WithFirstAttempt runs each new run's first attempt on the admitting
// process, as the old system did; without it every
// attempt is left to the claim loops, which is correct but lets the
// attempt land on another instance.
func WithFirstAttempt(f FirstAttempt) Option { return func(a *Admission) { a.first = f } }

// claimFirst claims run.attempt item of r in tx for this process. No local
// slot (none free, draining, no ClaimLoop) or a writer key still held (the
// stopped run before a continue has not let it go) writes nothing: the item
// stays Scheduled for any instance's ClaimLoop, which the key's release
// wakes.
func claimFirst(f FirstAttempt, tx store.Tx, r domain.Record, item workdomain.ItemID) error {
	if f == nil {
		return nil
	}
	err := f.In(tx, workapp.LocalClaim{Kind: KindAttempt, ItemID: item, FenceKey: kernel.WriterKey(r.Branch)})
	if errors.Is(err, workapp.ErrNoLocalSlot) || errors.Is(err, store.ErrLeaseHeld) {
		return nil
	}
	return err
}
