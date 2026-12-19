package domain

import (
	"cmp"
	"maps"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
)

// lineGraph is the tree's message tree with every message grouping cannot
// tell apart from its only child left out: it keeps each branch's turns,
// its first and last own message, every message another branch forks at
// and the own message after it. A left-out message has one child and is
// not a turn, so reach, depth and the oldest-first order of every fork's
// children (each subtree sorts by its first message) are those of the
// full tree.
type lineGraph struct {
	tree  map[kernel.BranchID]Entry
	kept  map[kernel.BranchID][]int64 // ascending
	nodes map[int64]*lineNode
	root  *lineNode
}

func newLineGraph(tree map[kernel.BranchID]Entry) *lineGraph {
	keep := map[kernel.BranchID]map[int64]bool{}
	add := func(b kernel.BranchID, no int64) {
		if no == 0 {
			return
		}
		if keep[b] == nil {
			keep[b] = map[int64]bool{}
		}
		keep[b][no] = true
	}
	for b, e := range tree {
		add(b, e.MaxNo)
		if len(e.Spans) > 0 {
			add(b, e.Spans[0].From)
		}
		for _, t := range e.Turns {
			add(b, t.No)
		}
		// An empty branch's fork point counts too: its entry ends there.
		if e.ForkNo != 0 {
			add(e.ForkAt.Branch, e.ForkNo)
			add(e.ForkAt.Branch, ownAfter(tree[e.ForkAt.Branch].Spans, e.ForkNo))
		}
	}
	g := &lineGraph{tree: tree, kept: map[kernel.BranchID][]int64{}, nodes: map[int64]*lineNode{},
		root: &lineNode{stop: -1}}
	for b, set := range keep {
		if _, ok := tree[b]; ok {
			g.kept[b] = slices.Sorted(maps.Keys(set))
		}
	}
	return g
}

// ownAfter is the branch's first own message after no, 0 when none.
func ownAfter(spans []NoSpan, no int64) int64 {
	for _, s := range spans {
		switch {
		case s.From > no:
			return s.From
		case s.To > no:
			return no + 1
		}
	}
	return 0
}

// node is message no of branch b with its parent chain; one whose branch
// or fork point is missing hangs at the root, as the old one outside the
// tree did.
func (g *lineGraph) node(b kernel.BranchID, no int64) *lineNode {
	if n, ok := g.nodes[no]; ok {
		return n
	}
	e := g.tree[b]
	n := &lineNode{no: no, stop: -1}
	if i, ok := slices.BinarySearchFunc(e.Turns, no, func(t TurnMark, no int64) int { return cmp.Compare(t.No, no) }); ok {
		n.turn, n.title, n.turnBranch, n.turnSource = true, e.Turns[i].Title, b, e.Turns[i].Source
	}
	g.nodes[no] = n
	parent := g.root
	kept := g.kept[b]
	if i, _ := slices.BinarySearch(kept, no); i > 0 {
		parent = g.node(b, kept[i-1])
	} else if e.ForkNo != 0 {
		parent = g.node(e.ForkAt.Branch, e.ForkNo)
	}
	parent.kids = append(parent.kids, n)
	return n
}
