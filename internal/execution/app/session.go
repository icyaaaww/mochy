package app

import (
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

type SessionWork struct {
	Run        kernel.RunID
	Background bool
}

type TurnState struct {
	Status, Error          string
	StartedAt, CompletedAt *time.Time
	Progress               []domain.Chunk
}

// SessionTool identifies a running tool and its available output.
type SessionTool struct {
	ID                        kernel.ExecID
	Call, Name, State, Output string
	Length                    *int
	Truncated                 bool
}

func (s *Service) RunningSessionTools(sn store.Snapshot, owner kernel.OwnerID, branch kernel.BranchID, run kernel.RunID, outputs bool, budget int) ([]SessionTool, error) {
	return s.d.Runs.RunningSessionTools(sn, owner, branch, run, outputs, budget)
}

func (s *Service) SessionWorkAt(sn store.Snapshot, owner kernel.OwnerID, notices []kernel.BranchID) (map[kernel.BranchID]SessionWork, error) {
	return s.d.Runs.SessionWorkAt(sn, owner, notices)
}

func (s *Service) SessionBranchAt(sn store.Snapshot, branch kernel.BranchID) (SessionWork, []kernel.BranchID, error) {
	return s.d.Runs.SessionBranchAt(sn, branch)
}

func (s *Service) LatestRunsAt(sn store.Snapshot, branches []kernel.BranchID) ([]*RunRow, error) {
	return s.d.Runs.LatestRunsAt(sn, branches)
}

func (s *Service) SessionTurnAt(sn store.Snapshot, owner kernel.OwnerID, branch kernel.BranchID, run kernel.RunID, progress bool) (TurnState, error) {
	return s.d.Runs.SessionTurnAt(sn, owner, branch, run, progress)
}
