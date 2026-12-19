package domain

import (
	"maps"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// LineTurns is how many user turns a branch grows past where it forked
// before it lists as a line of its own; shorter ones stay under their line
// (old BranchLineTurns).
const LineTurns = 3

// lineTitleRunes bounds a line title taken from a turn, the tree-title rule.
const lineTitleRunes = 15

func lineTitle(text string) string {
	if r := []rune(text); len(r) > lineTitleRunes {
		return string(r[:lineTitleRunes]) + "..."
	}
	return text
}

// lineMark is what grouping gives one listed entry.
type lineMark struct {
	group           string
	primary         bool
	title           string
	firstTurnNo     int64
	firstTurnBranch kernel.BranchID
	firstTurnSource wire.TitleSource
	primaryBranch   kernel.BranchID
}

// regroup puts the tree's listed user entries into lines (old
// GroupBranches) and marks every row whose line changed as touched. A
// change on one branch can regroup its siblings, so it reads the whole
// tree. Delegated entries and unlisted rows keep no line.
func regroup(tree map[kernel.BranchID]Entry, touched map[kernel.BranchID]bool) {
	marks := lineMarks(tree)
	for b, e := range tree {
		m := marks[b]
		if e.Group == m.group && e.Primary == m.primary && e.LineTitle == m.title {
			continue
		}
		e.Group, e.Primary, e.LineTitle = m.group, m.primary, m.title
		tree[b], touched[b] = e, true
	}
}

func lineMarks(tree map[kernel.BranchID]Entry) map[kernel.BranchID]lineMark {
	var stops []kernel.BranchID
	for _, b := range slices.Sorted(maps.Keys(tree)) {
		if e := tree[b]; e.Listed && e.Origin != OriginDelegation {
			stops = append(stops, b)
		}
	}
	if len(stops) == 0 {
		return nil
	}
	return marksOn(tree, stops, newLineGraph(tree))
}

func marksOn(tree map[kernel.BranchID]Entry, stops []kernel.BranchID, g *lineGraph) map[kernel.BranchID]lineMark {
	for i, b := range stops {
		e := tree[b]
		end := g.root
		switch {
		case e.MaxNo > 0:
			end = g.node(b, e.MaxNo)
		case e.ForkNo != 0:
			end = g.node(e.ForkAt.Branch, e.ForkNo)
		}
		// The entry is a child of its path's end, so an end another
		// branch still grows from is a fork like any other.
		end.kids = append(end.kids, &lineNode{no: end.no, stop: i, latest: e.LastActivityAt, pinned: e.Pinned})
	}
	g.root.measure()
	s := lineSet{stops: stops, marks: map[kernel.BranchID]lineMark{}}
	s.line(g.root, "0", false)
	return s.marks
}
