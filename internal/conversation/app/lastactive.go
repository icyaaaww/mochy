package app

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// LastActiveBranchIn resolves owner's tree to the branch a request naming
// only the tree writes on, by domain.TreeMap.Newest, in r's snapshot or
// Tx. A missing tree and one without a live branch are
// domain.ErrTreeNotFound; another owner's is domain.ErrForbidden (old
// ResolveThread).
func LastActiveBranchIn(ctx context.Context, r Reads, owner kernel.OwnerID, tree kernel.TreeID) (kernel.BranchID, error) {
	t, err := r.Trees().Get(ctx, tree)
	if err != nil {
		return "", err
	}
	if t.Owner() != owner {
		return "", domain.ErrForbidden
	}
	tm, _, err := r.Branches().Map(ctx, tree)
	if err != nil {
		return "", err
	}
	b, ok := tm.Newest()
	if !ok {
		return "", domain.ErrTreeNotFound
	}
	return b, nil
}
