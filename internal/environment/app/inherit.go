package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// InheritFocus is the admission write: it creates child's row, copying
// parent's focus, boundary and mounts, or a fresh personal root row when parent
// is empty, and returns child's effective BranchEnv. An existing child row is
// kept as it is, since admission runs again on a branch that already has one.
// r must be bound to the admission transaction.
func InheritFocus(ctx context.Context, r BranchEnvRepo, owner kernel.OwnerID, tree kernel.TreeID, parent, child kernel.BranchID) (*domain.BranchEnv, error) {
	e, _, err := r.Get(ctx, child)
	switch {
	case err == nil:
		return e, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	if parent != "" {
		p, _, err := r.Get(ctx, parent)
		if err != nil {
			return nil, err
		}
		e = domain.Inherit(p, child)
	} else {
		e = domain.NewBranchEnv(child, owner, tree)
	}
	if _, err = r.Save(ctx, e, 0); err != nil {
		return nil, err
	}
	return e, nil
}

// InheritFocusWithBoundary creates child's BranchEnv row inside the admission
// transaction and returns the branch's effective BranchEnv: when child already
// exists, its row is returned as-is; when parent is non-empty, child inherits
// parent's boundary, focus, focus_world_id, and mounts; when parent is empty,
// child starts with boundary (e.g. a newly minted isolated UUID or an inherited
// delegated isolated boundary).
func InheritFocusWithBoundary(ctx context.Context, r BranchEnvRepo, owner kernel.OwnerID, tree kernel.TreeID, parent, child kernel.BranchID, boundary domain.Boundary) (*domain.BranchEnv, error) {
	if parent != "" || !boundary.IsIsolated() {
		if parent == "" && !boundary.Valid() {
			return nil, domain.ErrInvalidBoundary
		}
		return InheritFocus(ctx, r, owner, tree, parent, child)
	}
	e, _, err := r.Get(ctx, child)
	switch {
	case err == nil:
		return e, nil
	case !errors.Is(err, store.ErrNotFound):
		return nil, err
	}
	e, err = domain.NewBranchEnvWithBoundary(child, owner, tree, boundary)
	if err != nil {
		return nil, err
	}
	if _, err = r.Save(ctx, e, 0); err != nil {
		return nil, err
	}
	return e, nil
}
