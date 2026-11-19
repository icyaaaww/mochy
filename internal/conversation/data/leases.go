package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// leases implements app.WriterLeases on the Repos Tx.
type leases struct{ *repos }

func (r leases) Acquire(_ context.Context, key string) (kernel.LeaseRef, error) {
	tx, err := r.writeTx()
	if err != nil {
		return kernel.LeaseRef{}, err
	}
	ref, err := r.db.Leases().Acquire(tx, key)
	return ref, held(err)
}

func (r leases) Release(_ context.Context, ref kernel.LeaseRef) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	return r.db.Leases().Release(tx, ref)
}

func (r leases) Forget(_ context.Context, key string) error {
	tx, err := r.writeTx()
	if err != nil {
		return err
	}
	return held(r.db.Leases().Forget(tx, key))
}

// held wraps store.ErrLeaseHeld as app.ErrLeaseHeld, keeping both in the
// chain.
func held(err error) error {
	if errors.Is(err, store.ErrLeaseHeld) {
		return fmt.Errorf("%w: %w", app.ErrLeaseHeld, err)
	}
	return err
}
