package app

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
)

// SubagentOrigin is the first delegation on a branch. Later runs retain
// this source even when they are independent execution roots.
type SubagentOrigin struct {
	Run          kernel.ExecID
	Owner        kernel.OwnerID
	Parent       kernel.ExecID
	ParentBranch kernel.BranchID
	ParentTree   kernel.TreeID
}

func (s *Service) SubagentOrigin(ctx context.Context, b kernel.BranchID) (*SubagentOrigin, error) {
	return s.d.Runs.Origin(ctx, b)
}

func (s *Service) SubagentOriginIn(ctx context.Context, u Unit, b kernel.BranchID) (*SubagentOrigin, error) {
	return u.Runs().Origin(ctx, b)
}

func (s *Service) LatestRunsIn(ctx context.Context, u Unit, bs []kernel.BranchID) ([]*RunRow, error) {
	return u.Runs().Latest(ctx, bs)
}

// SubagentWorkIn reads live work before pending notices are inspected. Branches
// includes b and its logical descendants, including their independent runs.
func (s *Service) SubagentWorkIn(ctx context.Context, u Unit, b kernel.BranchID, ending kernel.ExecID) ([]kernel.BranchID, bool, error) {
	return u.Runs().SubagentWork(ctx, b, ending)
}
