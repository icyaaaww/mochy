package data

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// BranchRows reads owner's branch b as the old history shape: its whole
// visible path with sibling options and context start, in one snapshot.
func (s *Store) BranchRows(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) (h domain.History, err error) {
	err = s.View(ctx, func(ctx context.Context, r app.Reads) (err error) {
		h, err = app.NewReadBranchRows(r.Branches()).Do(ctx, owner, b)
		return err
	})
	return h, err
}

// TreeRows reads every live branch's visible messages of owner's tree in
// one snapshot.
func (s *Store) TreeRows(ctx context.Context, owner kernel.OwnerID, tree kernel.TreeID) (rows []domain.Row, err error) {
	err = s.View(ctx, func(ctx context.Context, r app.Reads) (err error) {
		rows, err = app.NewReadTreeRows(r.Trees(), r.Branches()).Do(ctx, owner, tree)
		return err
	})
	return rows, err
}

// BranchLeaf is the branch to open for owner's branch b; running holds
// the branches a run is writing (nil: none), read before this snapshot.
func (s *Store) BranchLeaf(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, running map[kernel.BranchID]bool) (leaf kernel.BranchID, err error) {
	err = s.View(ctx, func(ctx context.Context, r app.Reads) (err error) {
		leaf, err = app.NewResolveLeaf(r.Branches()).Do(ctx, owner, b, running)
		return err
	})
	return leaf, err
}
