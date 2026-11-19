package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// InheritFocus is the admission write: it creates child's row, copying
// parent's focus and mounts, or a fresh root row when parent is empty. An
// existing child row is kept as it is, since admission runs again on a
// branch that already has one. r must be bound to the admission transaction.
func InheritFocus(ctx context.Context, r BranchEnvRepo, owner kernel.OwnerID, tree kernel.TreeID, parent, child kernel.BranchID) error {
	_, _, err := r.Get(ctx, child)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, store.ErrNotFound):
		return err
	}
	e := domain.NewBranchEnv(child, owner, tree)
	if parent != "" {
		p, _, err := r.Get(ctx, parent)
		if err != nil {
			return err
		}
		e = domain.Inherit(p, child)
	}
	_, err = r.Save(ctx, e, 0)
	return err
}
