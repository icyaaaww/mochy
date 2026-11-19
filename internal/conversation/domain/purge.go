package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Retention is how long a deleted branch stays recoverable before its
// purge: long enough for a user to notice a wrong delete after a month
// away and ask for it back, as long as a recording is kept.
const Retention = 30 * 24 * time.Hour

// PurgeDue is when a branch deleted at deletedAt is purged.
func PurgeDue(deletedAt time.Time) time.Time { return deletedAt.Add(Retention) }

// PurgeStep is one branch's purge: Drop removes its log, node index, meta,
// row and writer key; otherwise its log and node index are cut back to
// Keep, the highest seq a remaining branch forks at.
type PurgeStep struct {
	Branch kernel.BranchID
	Drop   bool
	Keep   kernel.Seq
}

// PurgeTime is a deleted branch's new schedule: DeletedAt as recorded and
// PurgeAt, zero once nothing is left to purge until another branch of the
// tree goes.
type PurgeTime struct {
	Branch    kernel.BranchID
	DeletedAt time.Time
	PurgeAt   time.Time
}

// PurgePlan is a tree's purge at one instant. Steps drop a branch only
// after every branch that forks from it or hangs on it; DropTree removes
// the tree row once its last branch goes; Times are written after the
// steps.
type PurgePlan struct {
	Tree     kernel.TreeID
	Steps    []PurgeStep
	DropTree bool
	Times    []PurgeTime
}

// PlanPurge plans purging the deleted branches of m that are due at now
// (old pruneBranch, deferred by Retention). A due branch goes whole once
// no remaining branch forks from it or hangs on it; otherwise only what
// follows its highest fork point goes, which no remaining path reads. A
// deleted branch with no DeletedAt (the previous version deleted it) is
// stamped now and waits its Retention. treeDeleted says the tree is
// deleted; its row goes with its last branch.
func PlanPurge(m TreeMap, treeDeleted bool, now time.Time) PurgePlan {
	due := func(r MapRow) bool { return r.Deleted && !r.DeletedAt.IsZero() && !r.PurgeAt.After(now) }
	gone := map[kernel.BranchID]bool{}
	var order []kernel.BranchID
	for changed := true; changed; {
		changed = false
		for _, x := range m.sorted() {
			if !gone[x] && due(m.Rows[x]) && m.unreferenced(x, gone) {
				gone[x], changed = true, true
				order = append(order, x)
			}
		}
	}
	p := PurgePlan{Tree: m.Tree, DropTree: treeDeleted && len(gone) == len(m.Rows)}
	for _, x := range order {
		p.Steps = append(p.Steps, PurgeStep{Branch: x, Drop: true})
	}
	for _, x := range m.sorted() {
		r := m.Rows[x]
		switch {
		case gone[x] || !r.Deleted:
		case r.DeletedAt.IsZero():
			p.Times = append(p.Times, PurgeTime{Branch: x, DeletedAt: now, PurgeAt: PurgeDue(now)})
		case due(r):
			if keep := m.keepFor(x, gone); keep < r.Head {
				p.Steps = append(p.Steps, PurgeStep{Branch: x, Keep: keep})
			}
			p.Times = append(p.Times, PurgeTime{Branch: x, DeletedAt: r.DeletedAt})
		}
	}
	return p
}

// unreferenced reports whether every branch that forks from x or hangs on
// x is in gone.
func (m TreeMap) unreferenced(x kernel.BranchID, gone map[kernel.BranchID]bool) bool {
	for y, r := range m.Rows {
		if y != x && !gone[y] && (r.Parent == x || r.Parent != "" && r.ForkAt.Branch == x) {
			return false
		}
	}
	return true
}

// keepFor is the highest seq of x a branch outside gone forks at.
func (m TreeMap) keepFor(x kernel.BranchID, gone map[kernel.BranchID]bool) kernel.Seq {
	var keep kernel.Seq
	for y, r := range m.Rows {
		if y != x && !gone[y] && r.Parent != "" && r.ForkAt.Branch == x {
			keep = max(keep, r.ForkAt.Seq)
		}
	}
	return keep
}
