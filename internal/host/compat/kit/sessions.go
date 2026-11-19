package kit

import (
	"context"
	envapp "github.com/mochyai/mochy/internal/environment/app"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// SessionRows are conversation's reads of the old session routes, each in
// one read snapshot: a branch's whole visible path, its tree's rows, and
// the branch to open for it given the branches a run is writing. A
// deleted or unknown branch is convdomain.ErrBranchDeleted or
// ErrBranchNotFound; another owner's ErrTreeNotFound. conversation/app's
// Service has them.
type SessionRows interface {
	BranchRows(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) (convdomain.History, error)
	BranchTreeRows(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) ([]convdomain.Row, error)
	BranchLeaf(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, running map[kernel.BranchID]bool) (kernel.BranchID, error)
}

// BranchDeleter deletes a branch the old way: the run writing it here is
// stopped and awaited, then the delete Tx takes the branch with its
// executions and queued input. An unknown or deleted branch is
// convdomain.ErrBranchNotFound, another owner's convdomain.ErrForbidden.
type BranchDeleter interface {
	Delete(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID) error
}

// Sessions serve the old session tree routes.
type Sessions struct {
	Rows    SessionRows
	Pin     convapp.SetPinned
	Delete  BranchDeleter
	Machine *envapp.SessionMachine
}
