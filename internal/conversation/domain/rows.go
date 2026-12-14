package domain

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// LogEntry is one stored entry of a branch log with what the store keeps
// beside it: the message number of a node (0 otherwise) and the write time.
type LogEntry struct {
	Seq kernel.Seq
	No  int64
	At  time.Time
	Raw wire.RawEntry
}

// Row is one visible message of a tree as a client shows it. ParentNo is
// the No of its nearest visible ancestor (0 for a first message); Branch
// is the live branch that shows it. Siblings is set when its parent has
// more than one visible child; StartsBranch then marks it a structural
// fork.
type Row struct {
	No           int64
	ParentNo     int64
	Ref          NodeRef
	Branch       kernel.BranchID
	At           time.Time
	Node         wire.Node
	Siblings     *Siblings
	StartsBranch bool
}

// Siblings is the switcher of a message: its 1-based place among the
// children of its parent that have its role, and all of them.
type Siblings struct {
	Current int
	Total   int
	Options []SiblingOption
}

type SiblingOption struct {
	No     int64
	Branch kernel.BranchID
}

// visible reports whether a client shows a node of role r as a message;
// injections are hidden context.
func visible(r wire.Role) bool { return r != wire.RoleInjection }

// IndexNode is one committed node as the node index keeps it: where it
// is, its message number and its role, without its body.
type IndexNode struct {
	Ref  NodeRef
	No   int64
	Role wire.Role
}

// bodyNode is a decoded node with its message number and write time.
type bodyNode struct {
	no   int64
	at   time.Time
	node wire.Node
}

// coverStep records the first live branch, by id, whose path covers up to upTo
// on an ancestor branch.
type coverStep struct {
	upTo   kernel.Seq
	branch kernel.BranchID
}

// LiveTree is what the live branches' paths read: each covered branch up
// to the last seq any of them reads, and the visible indexed nodes there.
type LiveTree struct {
	m     TreeMap
	paths map[kernel.BranchID]Path
	cover map[kernel.BranchID]kernel.Seq
	shown map[kernel.BranchID][]coverStep
	nodes map[kernel.BranchID][]IndexNode // visible and covered, by seq
}

func newLiveTree(m TreeMap, live []kernel.BranchID) (LiveTree, error) {
	x := LiveTree{
		m:     m,
		paths: make(map[kernel.BranchID]Path, len(live)),
		cover: map[kernel.BranchID]kernel.Seq{},
		shown: map[kernel.BranchID][]coverStep{},
	}
	for _, b := range live {
		p, err := m.Path(b)
		if err != nil {
			return LiveTree{}, err
		}
		x.paths[b] = p
		for _, pr := range p {
			if pr.UpTo > x.cover[pr.Branch] {
				x.cover[pr.Branch] = pr.UpTo
				x.shown[pr.Branch] = append(x.shown[pr.Branch], coverStep{upTo: pr.UpTo, branch: b})
			}
		}
	}
	return x, nil
}

// index keeps the visible nodes of idx the live paths read.
func (x *LiveTree) index(idx []IndexNode) {
	x.nodes = map[kernel.BranchID][]IndexNode{}
	for _, n := range idx {
		if visible(n.Role) && n.Ref.Seq <= x.cover[n.Ref.Branch] {
			x.nodes[n.Ref.Branch] = append(x.nodes[n.Ref.Branch], n)
		}
	}
	for _, ns := range x.nodes {
		slices.SortFunc(ns, func(a, c IndexNode) int { return cmp.Compare(a.Ref.Seq, c.Ref.Seq) })
	}
}

// decodeNodes decodes the nodes of b's log es up to upTo into into; es
// holds b's entries from seq 1 in order.
func decodeNodes(b kernel.BranchID, es []LogEntry, upTo kernel.Seq, into map[NodeRef]bodyNode) error {
	if kernel.Seq(len(es)) < upTo {
		return fmt.Errorf("%w: %s has %d entries, want %d", wire.ErrMalformedEntry, b, len(es), upTo)
	}
	for _, le := range es[:upTo] {
		e, err := wire.Upcast(le.Raw)
		if err != nil {
			return err
		}
		if n, ok := e.(wire.Node); ok {
			into[NodeRef{Branch: b, Seq: le.Seq}] = bodyNode{no: le.No, at: le.At, node: n}
		}
	}
	return nil
}

// liveUsers are the live user branches of m, sorted.
func (m TreeMap) liveUsers() []kernel.BranchID {
	var out []kernel.BranchID
	for b, r := range m.Rows {
		if !r.Deleted && r.Kind == wire.BranchUser {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return out
}

// LiveTree computes the paths all live user branches read.
func (m TreeMap) LiveTree() (LiveTree, error) {
	return newLiveTree(m, m.liveUsers())
}

// Cover yields the last seq read on each branch, excluding unused tails.
func (x LiveTree) Cover() iter.Seq2[kernel.BranchID, kernel.Seq] {
	return maps.All(x.cover)
}

// TreeRows are the visible messages every live user branch reads, in No
// order, with the sibling options of each (old internal/biz/conversation.go
// MessageBranches over internal/service/chat.go GetTree): a hidden node is
// skipped and its children hang on its nearest visible ancestor; children
// are grouped by (parent, role) and get options only when the parent has
// more than one child. Delegate branches are not part of the tree. logs[b]
// holds b's entries from seq 1 through the last seq in Cover.
func (x LiveTree) TreeRows(logs map[kernel.BranchID][]LogEntry) ([]Row, error) {
	bodies := map[NodeRef]bodyNode{}
	for b, upTo := range x.cover {
		if err := decodeNodes(b, logs[b], upTo, bodies); err != nil {
			return nil, err
		}
	}
	idx := make([]IndexNode, 0, len(bodies))
	for r, bn := range bodies {
		idx = append(idx, IndexNode{Ref: r, No: bn.no, Role: bn.node.Role})
	}
	x.index(idx)
	rows := x.rows()
	return rows, fill(rows, bodies)
}

type forkVisit uint8

const (
	forkUnseen forkVisit = iota
	forkVisiting
	forkDone
)

// rows are the visible covered nodes in No order with their parents,
// branches and siblings; each Node holds only its role until fill.
func (x LiveTree) rows() []Row {
	total := 0
	for _, ns := range x.nodes {
		total += len(ns)
	}
	if total == 0 {
		return nil
	}
	forkNo := make(map[kernel.BranchID]int64, len(x.m.Rows))
	state := make(map[kernel.BranchID]forkVisit, len(x.m.Rows))
	var forkVisible func(kernel.BranchID) int64
	visibleAt := func(r NodeRef) int64 {
		ns := x.nodes[r.Branch]
		i := sort.Search(len(ns), func(i int) bool { return ns[i].Ref.Seq > r.Seq })
		if i > 0 {
			return ns[i-1].No
		}
		return forkVisible(r.Branch)
	}
	forkVisible = func(b kernel.BranchID) int64 {
		switch state[b] {
		case forkDone:
			return forkNo[b]
		case forkVisiting:
			return 0
		}
		state[b] = forkVisiting
		var no int64
		if row, ok := x.m.Rows[b]; ok && row.Parent != "" {
			no = visibleAt(row.ForkAt)
		}
		forkNo[b] = no
		state[b] = forkDone
		return no
	}

	rows := make([]Row, 0, total)
	for b, ns := range x.nodes {
		prev := forkVisible(b)
		parent := prev
		var lastSeq kernel.Seq
		_, self := x.paths[b]
		steps := x.shown[b]
		cur := 0
		for j, n := range ns {
			if j == 0 || n.Ref.Seq != lastSeq {
				parent = prev
				lastSeq = n.Ref.Seq
			}
			prev = n.No
			shown := b
			if !self && n.Ref.Seq >= 1 {
				for cur < len(steps) && steps[cur].upTo < n.Ref.Seq {
					cur++
				}
				if cur < len(steps) {
					shown = steps[cur].branch
				}
			}
			rows = append(rows, Row{
				No:       n.No,
				ParentNo: parent,
				Ref:      n.Ref,
				Branch:   shown,
				Node:     wire.Node{Role: n.Role},
			})
		}
	}
	slices.SortFunc(rows, func(a, b Row) int { return cmp.Compare(a.No, b.No) })
	setSiblings(rows)
	return rows
}

// fill sets each row's node and write time from bodies; a row the index
// has and the log does not is a malformed log.
func fill(rows []Row, bodies map[NodeRef]bodyNode) error {
	for i := range rows {
		bn, ok := bodies[rows[i].Ref]
		if !ok {
			return fmt.Errorf("%w: indexed node %s:%d is not in its log", wire.ErrMalformedEntry, rows[i].Ref.Branch, rows[i].Ref.Seq)
		}
		rows[i].Node, rows[i].At = bn.node, bn.at
	}
	return nil
}

func setSiblings(rows []Row) {
	children := make(map[int64]int, len(rows))
	forked := 0
	for _, r := range rows {
		c := children[r.ParentNo] + 1
		children[r.ParentNo] = c
		if c == 2 {
			forked++
		}
	}
	if forked == 0 {
		return
	}
	type key struct {
		parent int64
		role   wire.Role
	}
	groups := make(map[key][]int, forked*2)
	for i, r := range rows {
		if children[r.ParentNo] <= 1 {
			continue
		}
		k := key{r.ParentNo, r.Node.Role}
		groups[k] = append(groups[k], i)
	}
	for _, idx := range groups {
		opts := make([]SiblingOption, len(idx))
		for j, i := range idx {
			opts[j] = SiblingOption{No: rows[i].No, Branch: rows[i].Branch}
		}
		for j, i := range idx {
			rows[i].Siblings = &Siblings{Current: j + 1, Total: len(idx), Options: opts}
			rows[i].StartsBranch = true
		}
	}
}
