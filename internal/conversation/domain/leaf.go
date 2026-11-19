package domain

import (
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Tips returns the leaf-rule view of the live user branches, sorted by
// branch; running reports the branches a run is writing (nil: none).
// Delegate branches do not belong to the user's tree and are left out.
func (m TreeMap) Tips(running func(kernel.BranchID) bool) []wire.BranchTip {
	var out []wire.BranchTip
	for b, r := range m.Rows {
		if r.Deleted || r.Kind != wire.BranchUser {
			continue
		}
		t := wire.BranchTip{Branch: b, ForkAt: r.ForkAt, Running: running != nil && running(b)}
		if r.LeafSeq > 0 {
			t.Tail = NodeRef{Branch: b, Seq: r.LeafSeq}
		}
		out = append(out, t)
	}
	slices.SortFunc(out, func(a, c wire.BranchTip) int { return compareID(a.Branch, c.Branch) })
	return out
}

func compareID(a, b kernel.BranchID) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// ResolveLeaf is the branch to open for b: b itself when it is a leaf or
// running, else the most recently active entry among the branches whose
// path runs through b's tail (those grown from it and anything branching
// off them); a branch forked from the middle of b does not count. An
// entry has a node of its own or a running run. A delegate resolves to
// itself. A missing or deleted b is ErrBranchNotFound (old
// internal/service/branch.go:54-90).
func (m TreeMap) ResolveLeaf(b kernel.BranchID, running func(kernel.BranchID) bool) (kernel.BranchID, error) {
	r, ok := m.Rows[b]
	if !ok || r.Deleted {
		return "", ErrBranchNotFound
	}
	if r.Kind != wire.BranchUser {
		return b, nil
	}
	tips := m.Tips(running)
	i := slices.IndexFunc(tips, func(t wire.BranchTip) bool { return t.Branch == b })
	self := tips[i]
	if self.Running || wire.IsLeaf(tips, self) {
		return b, nil
	}
	below := map[kernel.BranchID]bool{}
	for grew := true; grew; {
		grew = false
		for _, t := range tips {
			if below[t.Branch] || t.Branch == b {
				continue
			}
			if t.ForkAt == self.Tail || below[t.ForkAt.Branch] {
				below[t.Branch], grew = true, true
			}
		}
	}
	best, bestAt := b, time.Time{}
	for _, t := range tips {
		if !below[t.Branch] || !(t.Own() || t.Running) || !wire.IsLeaf(tips, t) {
			continue
		}
		at := m.activeAt(t.Branch)
		if best == b || at.After(bestAt) || (at.Equal(bestAt) && t.Branch > best) {
			best, bestAt = t.Branch, at
		}
	}
	return best, nil
}

// activeAt is when b last changed: its last own node, else its creation.
func (m TreeMap) activeAt(b kernel.BranchID) time.Time {
	r := m.Rows[b]
	if r.LeafAt.IsZero() {
		return r.CreatedAt
	}
	return r.LeafAt
}
