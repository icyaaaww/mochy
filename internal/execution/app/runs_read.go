package app

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// RunReader reads committed run rows outside a Tx; execution/data's
// RunReader is one. Lookups return nil when there is none, Get
// ErrNotFound.
type RunReader interface {
	Origin(ctx context.Context, b kernel.BranchID) (*SubagentOrigin, error)
	Get(ctx context.Context, id kernel.ExecID) (*RunRow, error)
	Active(ctx context.Context, b kernel.BranchID) (*RunRow, error)
	Last(ctx context.Context, b kernel.BranchID) (*RunRow, error)
	LastAgent(ctx context.Context, tree kernel.TreeID, b kernel.BranchID) (*RunRow, error)
	ByKey(ctx context.Context, o kernel.OwnerID, key string) (*RunRow, error)
	ListActive(ctx context.Context, o kernel.OwnerID) ([]*RunRow, error)
	LiveBranchRuns(ctx context.Context, o kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error)
	// RunningTasks reads live background sessions and their handles in the caller's tree.
	RunningTasks(ctx context.Context, sc ToolScope, tool string) ([]Session, error)
	// ReadTasks reads the task view of tree for o, as RunRepo.Tasks, in a
	// snapshot of its own that never waits for the writer, and runs fn on
	// its rows and that snapshot's streams.
	ReadTasks(ctx context.Context, o kernel.OwnerID, tree kernel.TreeID, withAgents bool, fn func([]Task, []TaskAgent, StreamReads) error) error
	// These reads join the caller's snapshot so status, output and history agree.
	RunningSessionTools(sn store.Snapshot, owner kernel.OwnerID, branch kernel.BranchID, run kernel.RunID, outputs bool, budget int) ([]SessionTool, error)
	SessionWorkAt(sn store.Snapshot, owner kernel.OwnerID, notices []kernel.BranchID) (map[kernel.BranchID]SessionWork, error)
	SessionBranchAt(sn store.Snapshot, branch kernel.BranchID) (SessionWork, []kernel.BranchID, error)
	LatestRunsAt(sn store.Snapshot, branches []kernel.BranchID) ([]*RunRow, error)
	SessionTurnAt(sn store.Snapshot, owner kernel.OwnerID, branch kernel.BranchID, run kernel.RunID, progress bool) (TurnState, error)
}

// The run side table's use cases: the committed reads, then the
// In forms bound to the caller's Tx. Missing is nil, except RunOf and
// RunIn, which return ErrNotFound.

func (s *Service) RunOf(ctx context.Context, id kernel.ExecID) (*RunRow, error) {
	return s.d.Runs.Get(ctx, id)
}

func (s *Service) ActiveRun(ctx context.Context, b kernel.BranchID) (*RunRow, error) {
	return s.d.Runs.Active(ctx, b)
}

func (s *Service) LastRun(ctx context.Context, b kernel.BranchID) (*RunRow, error) {
	return s.d.Runs.Last(ctx, b)
}

func (s *Service) LastAgentRun(ctx context.Context, tree kernel.TreeID, b kernel.BranchID) (*RunRow, error) {
	return s.d.Runs.LastAgent(ctx, tree, b)
}

func (s *Service) RunByKey(ctx context.Context, o kernel.OwnerID, key string) (*RunRow, error) {
	return s.d.Runs.ByKey(ctx, o, key)
}

func (s *Service) ListActiveRuns(ctx context.Context, o kernel.OwnerID) ([]*RunRow, error) {
	return s.d.Runs.ListActive(ctx, o)
}

// LiveBranchRuns lists, outside a Tx, o's run executions on bs that have not
// ended or still keep a live descendant, in id order.
func (s *Service) LiveBranchRuns(ctx context.Context, o kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error) {
	return s.d.Runs.LiveBranchRuns(ctx, o, bs)
}

func (s *Service) RunIn(ctx context.Context, u Unit, id kernel.ExecID) (*RunRow, error) {
	return u.Runs().Get(ctx, id)
}

func (s *Service) ActiveRunIn(ctx context.Context, u Unit, b kernel.BranchID) (*RunRow, error) {
	return u.Runs().Active(ctx, b)
}

func (s *Service) RunByKeyIn(ctx context.Context, u Unit, o kernel.OwnerID, key string) (*RunRow, error) {
	return u.Runs().ByKey(ctx, o, key)
}
