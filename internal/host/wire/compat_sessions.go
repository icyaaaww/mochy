package wire

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// BranchDelete deletes a branch (old DeleteSession) with run's
// DeleteBranch: in one Tx it takes the branch, stops its executions with
// reason Deleted (no user stop: queued input elsewhere stays, nothing
// wakes) and withdraws its queued input. The run writing it stops through
// its holder's StopWatch, on this instance or another alike, and its
// appends after the delete are refused as the branch is deleted (D-r4-2).
// Errors are DeleteBranch's.
type BranchDelete struct {
	Tx runapp.DeleteBranch
}

func (d BranchDelete) Delete(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) error {
	_, err := d.Tx.DoVisible(ctx, owner, b)
	return err
}
