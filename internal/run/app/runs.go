package app

import (
	"context"
	"errors"
	"fmt"

	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// Runs is the RunStore over execution's run rows, read through
// execution/app's run use cases, and Bind the Binder of a writer Tx.
type Runs struct{ exec *execapp.Service }

var _ RunStore = (*Runs)(nil)

func NewRuns(exec *execapp.Service) *Runs { return &Runs{exec: exec} }

// Bind returns run's repositories in tx.
func (s *Runs) Bind(tx store.Tx) RunRepos { return txRuns{exec: s.exec, u: s.exec.Unit(tx)} }

func (s *Runs) Origin(ctx context.Context, b kernel.BranchID) (*execapp.SubagentOrigin, error) {
	return s.exec.SubagentOrigin(ctx, b)
}

func (s *Runs) Get(ctx context.Context, id kernel.RunID) (domain.Record, error) {
	row, err := s.exec.RunOf(ctx, kernel.ExecOf(id))
	return getRecord(id, row, err)
}

func (s *Runs) Active(ctx context.Context, b kernel.BranchID) (*domain.Record, error) {
	return optRecord(s.exec.ActiveRun(ctx, b))
}

func (s *Runs) Last(ctx context.Context, b kernel.BranchID) (*domain.Record, error) {
	return optRecord(s.exec.LastRun(ctx, b))
}

func (s *Runs) LastAgent(ctx context.Context, tree kernel.TreeID, b kernel.BranchID) (*domain.Record, error) {
	return optRecord(s.exec.LastAgentRun(ctx, tree, b))
}

func (s *Runs) ByAdmitKey(ctx context.Context, o kernel.OwnerID, k domain.AdmitKey) (*domain.Record, error) {
	return optRecord(s.exec.RunByKey(ctx, o, string(k)))
}

func (s *Runs) ListActive(ctx context.Context, o kernel.OwnerID) ([]domain.Record, error) {
	rows, err := s.exec.ListActiveRuns(ctx, o)
	if err != nil {
		return nil, err
	}
	out := make([]domain.Record, len(rows))
	for i, row := range rows {
		out[i] = recordOf(row)
	}
	return out, nil
}

// txRuns are the run rows of one Tx.
type txRuns struct {
	exec *execapp.Service
	u    execapp.Unit
}

func (t txRuns) Origin(ctx context.Context, b kernel.BranchID) (*execapp.SubagentOrigin, error) {
	return t.exec.SubagentOriginIn(ctx, t.u, b)
}

func (t txRuns) Get(ctx context.Context, id kernel.RunID) (domain.Record, error) {
	row, err := t.exec.RunIn(ctx, t.u, kernel.ExecOf(id))
	return getRecord(id, row, err)
}

func (t txRuns) Active(ctx context.Context, b kernel.BranchID) (*domain.Record, error) {
	return optRecord(t.exec.ActiveRunIn(ctx, t.u, b))
}

func (t txRuns) ByAdmitKey(ctx context.Context, o kernel.OwnerID, k domain.AdmitKey) (*domain.Record, error) {
	return optRecord(t.exec.RunByKeyIn(ctx, t.u, o, string(k)))
}

func getRecord(id kernel.RunID, row *execapp.RunRow, err error) (domain.Record, error) {
	if errors.Is(err, execapp.ErrNotFound) {
		return domain.Record{}, fmt.Errorf("%w: %s", domain.ErrRunNotFound, id)
	}
	if err != nil {
		return domain.Record{}, err
	}
	return recordOf(row), nil
}
