package domain

import (
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// DeletePlan is one branch deletion: every branch in Tombstones is marked
// deleted (nothing is purged now: the delete stays recoverable for
// Retention, then PlanPurge removes it), and the tree is marked deleted
// with its last user branch. Events holds one
// BranchDeleted per tombstone, in Tombstones order.
type DeletePlan struct {
	Tree       kernel.TreeID
	Tombstones []kernel.BranchID
	DeleteTree bool
	Events     []wire.BranchDeleted
}

// PlanBranchDelete plans deleting b; running reports the branches a run is
// writing (nil: none). It climbs by the msg/wire leaf rule (old
// climbableParent): once b goes, the branch b was forked from goes too
// when b forked at its tail, no run writes it and no other live branch
// grows from that tail; and so on upward. An idle empty branch forked at
// a node of a tombstone goes with it, and so does every delegate whose
// nearest user ancestor goes. A missing or deleted b is ErrBranchDeleted.
func PlanBranchDelete(m TreeMap, b kernel.BranchID, running func(kernel.BranchID) bool) (DeletePlan, error) {
	r, ok := m.Rows[b]
	if !ok || r.Deleted {
		return DeletePlan{}, ErrBranchDeleted
	}
	if running == nil {
		running = func(kernel.BranchID) bool { return false }
	}
	dead := map[kernel.BranchID]bool{b: true}
	order := []kernel.BranchID{b}
	add := func(x kernel.BranchID) {
		if !dead[x] {
			dead[x] = true
			order = append(order, x)
		}
	}
	for x := b; ; {
		p, ok := m.climbable(x, dead, running)
		if !ok {
			break
		}
		add(p)
		x = p
	}
	keep := m.kept(dead, running)
	for _, x := range m.sorted() {
		row := m.Rows[x]
		at := row.ForkAt
		if !row.Deleted && !dead[x] && row.Kind == wire.BranchUser && row.LeafSeq == 0 && !running(x) &&
			dead[at.Branch] && at.Seq > keep[at.Branch] {
			add(x)
		}
	}
	userLeft := false
	for _, x := range m.sorted() {
		row := m.Rows[x]
		if row.Deleted || dead[x] {
			continue
		}
		if row.Kind != wire.BranchUser && m.deadAncestor(x, dead) {
			add(x)
			continue
		}
		if row.Kind == wire.BranchUser {
			userLeft = true
		}
	}
	plan := DeletePlan{Tree: m.Tree, Tombstones: order, DeleteTree: !userLeft}
	for _, x := range order {
		plan.Events = append(plan.Events, wire.BranchDeleted{Tree: m.Tree, Branch: x})
	}
	return plan, nil
}

// climbable returns the branch x was forked from when it goes with x: a
// live, idle user branch whose tail is x's fork point and from which no
// live branch other than the dead ones grows.
func (m TreeMap) climbable(x kernel.BranchID, dead map[kernel.BranchID]bool, running func(kernel.BranchID) bool) (kernel.BranchID, bool) {
	at := m.Rows[x].ForkAt
	p, ok := m.Rows[at.Branch]
	if m.Rows[x].Parent == "" || !ok || p.Deleted || dead[at.Branch] || p.Kind != wire.BranchUser {
		return "", false
	}
	if p.LeafSeq == 0 || p.LeafSeq != at.Seq || running(at.Branch) {
		return "", false
	}
	var tips []wire.BranchTip
	for _, t := range m.Tips(running) {
		if !dead[t.Branch] {
			tips = append(tips, t)
		}
	}
	if wire.GrowsFrom(tips, at, at.Branch) {
		return "", false
	}
	return at.Branch, true
}

// kept is, per dead branch, the highest seq of it another live branch
// still grows from (old keep): an idle empty branch forked at or below it
// hangs on a node that branch still reaches, and stays.
func (m TreeMap) kept(dead map[kernel.BranchID]bool, running func(kernel.BranchID) bool) map[kernel.BranchID]kernel.Seq {
	keep := map[kernel.BranchID]kernel.Seq{}
	for _, t := range m.Tips(running) {
		if dead[t.Branch] || !(t.Own() || t.Running) || !dead[t.ForkAt.Branch] {
			continue
		}
		keep[t.ForkAt.Branch] = max(keep[t.ForkAt.Branch], t.ForkAt.Seq)
	}
	return keep
}

// deadAncestor reports whether the nearest user ancestor of x is dead.
func (m TreeMap) deadAncestor(x kernel.BranchID, dead map[kernel.BranchID]bool) bool {
	for range len(m.Rows) {
		r, ok := m.Rows[x]
		if !ok || r.Parent == "" {
			return !ok
		}
		x = r.Parent
		if dead[x] || m.Rows[x].Deleted {
			return true
		}
		if m.Rows[x].Kind == wire.BranchUser {
			return false
		}
	}
	return false
}

func (m TreeMap) sorted() []kernel.BranchID {
	out := make([]kernel.BranchID, 0, len(m.Rows))
	for x := range m.Rows {
		out = append(out, x)
	}
	slices.Sort(out)
	return out
}
