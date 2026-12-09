package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// BranchEpisode is the per-branch running episode summary stored in
// branch_episodes. CoveredUpToSeq is in BranchID's own physical log sequence
// space (0 when only an ancestor summary up to the fork point was inherited).
type BranchEpisode struct {
	BranchID       kernel.BranchID
	CoveredUpToSeq kernel.Seq
	SummaryText    string
	UpdatedAt      time.Time
}

// CanInheritEpisode reports whether a child branch forking parent at forkSeq
// may inherit parent's episode summary without leaking post-fork messages.
// Forking at seq <= 1 (root genesis) has no prior messages to inherit.
func CanInheritEpisode(parent BranchEpisode, forkSeq kernel.Seq) bool {
	return parent.SummaryText != "" && forkSeq > 1 && parent.CoveredUpToSeq <= forkSeq
}

// InheritedEpisode returns child's initial episode inherited from parent up to
// the fork point. CoveredUpToSeq is reset to 0 in child's own coordinate space
// because child's physical log restarts at seq 1 (genesis).
func InheritedEpisode(child kernel.BranchID, parent BranchEpisode) BranchEpisode {
	return BranchEpisode{
		BranchID:       child,
		CoveredUpToSeq: 0,
		SummaryText:    parent.SummaryText,
		UpdatedAt:      parent.UpdatedAt,
	}
}
