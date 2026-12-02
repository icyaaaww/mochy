package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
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

// PhysicalEntry is one upcast entry read directly from a branch's physical log
// sequence range together with its committed timestamp.
type PhysicalEntry struct {
	Ref   wire.NodeRef
	Entry wire.Entry
	At    time.Time
}

// PhysicalSlice is a contiguous physical range [FromSeq, ToSeq] read from one
// branch's log, skipping structural genesis (seq 1).
type PhysicalSlice struct {
	TreeID   kernel.TreeID
	BranchID kernel.BranchID
	Head     kernel.Seq
	FromSeq  kernel.Seq
	ToSeq    kernel.Seq
	Entries  []PhysicalEntry
}

// ClampPhysicalRange normalizes [fromSeq, toSeq] against a branch's head while
// skipping structural genesis (seq 1). ok is false when the resulting range is
// empty.
func ClampPhysicalRange(fromSeq, toSeq, head kernel.Seq) (lo, hi kernel.Seq, ok bool) {
	if toSeq <= 0 || head < 2 {
		return 0, 0, false
	}
	lo = max(fromSeq, 2)
	hi = min(toSeq, head)
	if hi < lo {
		return lo, hi, false
	}
	return lo, hi, true
}
