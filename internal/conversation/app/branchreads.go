package app

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// BranchReads is the branch reads of one snapshot or Tx: the same methods
// the store offers outside one, for a caller that already holds a handle.
type BranchReads struct{ R Reads }

func (b BranchReads) Status(ctx context.Context, id kernel.BranchID) (domain.BranchStatus, error) {
	return BranchStatusOf(ctx, b.R, id)
}

func (b BranchReads) TreeOwner(ctx context.Context, tree kernel.TreeID) (kernel.OwnerID, error) {
	return TreeOwnerOf(ctx, b.R, tree)
}

func (b BranchReads) Tail(ctx context.Context, id kernel.BranchID) (domain.Tail, error) {
	return TailOf(ctx, b.R, id)
}

func (b BranchReads) Leaf(ctx context.Context, id kernel.BranchID) (kernel.NodeID, error) {
	return LeafOf(ctx, b.R, id)
}

func (b BranchReads) Dangling(ctx context.Context, id kernel.BranchID, run kernel.RunID) ([]kernel.Pos, error) {
	return DanglingOf(ctx, b.R, id, run)
}
