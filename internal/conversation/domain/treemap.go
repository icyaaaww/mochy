package domain

import (
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// BranchRow is the immutable identity of a branch: where it hangs in the
// tree. Parent is the branch it was forked from, ForkAt the node it forked
// at, which may lie on an ancestor of Parent. The root has neither.
type BranchRow struct {
	Tree      kernel.TreeID
	Branch    kernel.BranchID
	Parent    kernel.BranchID
	ForkAt    NodeRef
	Kind      BranchKind
	CreatedAt time.Time
}

// BranchActivity is a branch and the time of its last log event, its own
// node or its genesis: the session's last activity.
type BranchActivity struct {
	Branch kernel.BranchID
	At     time.Time
}

// MapRow is one branch of a TreeMap. LeafSeq and LeafAt are the seq and
// write time of the branch's own last node, zero when it has none.
// DeletedAt and PurgeAt are a deleted branch's purge schedule (PlanPurge),
// zero when unset.
type MapRow struct {
	BranchRow
	Head      kernel.Seq
	Leaf      kernel.NodeID
	Deleted   bool
	LeafSeq   kernel.Seq
	LeafAt    time.Time
	DeletedAt time.Time
	PurgeAt   time.Time
}

// TreeMap is the branch structure of one tree, one row per branch.
type TreeMap struct {
	Tree kernel.TreeID
	Root kernel.BranchID
	Rows map[kernel.BranchID]MapRow
}

// NewTreeMap indexes rows; the root is the row without a parent.
func NewTreeMap(tree kernel.TreeID, rows []MapRow) TreeMap {
	m := TreeMap{Tree: tree, Rows: make(map[kernel.BranchID]MapRow, len(rows))}
	for _, r := range rows {
		m.Rows[r.Branch] = r
		if r.Parent == "" {
			m.Root = r.Branch
		}
	}
	return m
}

// Newest is the live branch a request naming only the tree continues on:
// a branch with a node of its own beats one without, then the newer leaf
// write, then the larger id. The leaf is a branch's last appended node, so
// its write time is the branch's newest. ok is false when no branch is
// live.
func (m TreeMap) Newest() (kernel.BranchID, bool) {
	var best *MapRow
	for _, r := range m.Rows {
		if !r.Deleted && (best == nil || newer(r, *best)) {
			best = &r
		}
	}
	if best == nil {
		return "", false
	}
	return best.Branch, true
}

func newer(a, b MapRow) bool {
	if a.LeafSeq != 0 != (b.LeafSeq != 0) {
		return a.LeafSeq != 0
	}
	if !a.LeafAt.Equal(b.LeafAt) {
		return a.LeafAt.After(b.LeafAt)
	}
	return a.Branch > b.Branch
}

// Path returns the prefixes from the root to b, b last with UpTo its head.
// The index of a prefix is the first component of PathOrd.
func (m TreeMap) Path(b kernel.BranchID) (Path, error) {
	r, ok := m.Rows[b]
	if !ok {
		return nil, ErrBranchDeleted
	}
	var rev Path
	rev = append(rev, PrefixRef{Branch: b, UpTo: r.Head})
	for r.Parent != "" {
		at := r.ForkAt
		rev = append(rev, PrefixRef{Branch: at.Branch, UpTo: at.Seq})
		if r, ok = m.Rows[at.Branch]; !ok || len(rev) > len(m.Rows) {
			return nil, ErrForkPointInvalid
		}
	}
	slices.Reverse(rev)
	return rev, nil
}

// Leaves returns the live user branches that are leaves by the msg/wire
// leaf rule with no run counted as running, sorted. Delegate branches are
// never leaves.
func (m TreeMap) Leaves() []kernel.BranchID {
	tips := m.Tips(nil)
	var out []kernel.BranchID
	for _, t := range tips {
		if wire.IsLeaf(tips, t) {
			out = append(out, t.Branch)
		}
	}
	slices.Sort(out)
	return out
}
