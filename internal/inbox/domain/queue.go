package domain

import (
	"cmp"
	"slices"
)

// Claimable: at Admission every Pending Item; at RoundBoundary TaskNotices
// and NextCall or SendNow Turns, since only a Queued (run_end) Turn waits
// for a new run (D-inbox-3, reversed to the old rule).
func Claimable(it Item, at Boundary) bool {
	if it.state != StatePending {
		return false
	}
	switch at {
	case Admission:
		return true
	case RoundBoundary:
		return it.kind == TaskNotice || it.mode != Queued
	}
	return false
}

// SelectClaimable returns the indexes of items that one claim at takes, in
// Seq order, at most ClaimBatch. Indexes let the caller keep per-item
// versions alongside.
func SelectClaimable(items []Item, at Boundary) []int {
	var idx []int
	for i, it := range items {
		if Claimable(it, at) {
			idx = append(idx, i)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(items[a].seq, items[b].seq) })
	if len(idx) > ClaimBatch {
		idx = idx[:ClaimBatch]
	}
	return idx
}
