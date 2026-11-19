package app

import (
	"context"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
)

func (s Stores) subagentPending(ctx context.Context, l *actapp.Listing, r domain.Record, o execdomain.Outcome) (bool, error) {
	u := s.Exec.Unit(l.Tx())
	branches, live, err := s.Exec.SubagentWorkIn(ctx, u, r.Branch, r.Exec())
	if err != nil || live {
		return live, err
	}
	rows, err := s.Exec.LatestRunsIn(ctx, u, branches)
	if err != nil {
		return false, err
	}
	ids := make([]kernel.RunID, len(rows))
	for i, row := range rows {
		ids[i] = kernel.RunID(row.ID)
	}
	// Read notices after live work: completion and its notice commit together.
	notices, err := s.inbox(l).Items.NoticeStates(ctx, branches, ids)
	if err != nil {
		return false, err
	}
	r.State, r.Outcome = execdomain.StateEnded, o
	return len(wakeBranches(rows, notices, &r)) != 0, nil
}

// A failed wake counts only when a newer notice can actually start another run.
func wakeBranches(rows []*execapp.RunRow, notices []inboxapp.NoticeState, ending *domain.Record) []kernel.BranchID {
	var wakes []kernel.BranchID
	pending := make(map[kernel.BranchID]int64)
	claimed := make(map[kernel.RunID]int64)
	for _, n := range notices {
		if n.Pending {
			pending[n.Branch] = max(pending[n.Branch], n.Newest)
		}
		if n.ClaimedBy != "" {
			claimed[n.ClaimedBy] = max(claimed[n.ClaimedBy], n.Newest)
		}
	}
	for _, row := range rows {
		last := recordOf(row)
		if ending != nil && last.ID == ending.ID {
			last = *ending
		}
		if domain.DecideWake(domain.WakeState{Last: &last, Newest: pending[last.Branch], LastClaimed: claimed[last.ID]}) == domain.WakeAdmit {
			wakes = append(wakes, last.Branch)
		}
	}
	return wakes
}
