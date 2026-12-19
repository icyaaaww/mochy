package domain

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// lineNode is a message of the line graph, or an entry ending at one.
type lineNode struct {
	no         int64
	turn       bool
	title      string
	turnBranch kernel.BranchID
	turnSource wire.TitleSource
	kids       []*lineNode
	// stop is the index of the entry ending here, -1 on a message.
	stop int
	// Below this node, n included: reach[j] is the earliest message number
	// where one path has j+1 turns (0 for none yet); newest entry; any
	// pinned entry. Message numbers are commit order, so the first to
	// reach a count stays first.
	reach  [LineTurns]int64
	depth  int // turns on the longest path, at most LineTurns
	latest time.Time
	pinned bool
}

func (n *lineNode) long() bool { return n.depth == LineTurns }

func (n *lineNode) deep() bool { return n.pinned || n.long() }

func (n *lineNode) measure() {
	// Oldest first: an entry ending at a message carries its number, so it
	// precedes what grew from it.
	slices.SortFunc(n.kids, func(a, b *lineNode) int {
		return cmp.Or(cmp.Compare(a.no, b.no), cmp.Compare(a.stop, b.stop))
	})
	var below [LineTurns]int64
	for _, k := range n.kids {
		k.measure()
		for j, at := range k.reach {
			if at != 0 && (below[j] == 0 || at < below[j]) {
				below[j] = at
			}
		}
		if k.latest.After(n.latest) {
			n.latest = k.latest
		}
		n.pinned = n.pinned || k.pinned
	}
	n.reach = below
	if n.turn { // every path below has one more turn, the first being n
		n.reach[0] = n.no
		copy(n.reach[1:], below[:LineTurns-1])
	}
	for n.depth < LineTurns && n.reach[n.depth] != 0 {
		n.depth++
	}
}

// next is the child that continues n's line: the first to grow long, else
// the oldest holding a pin, else the longest, the most recently active
// among equals. One that grows long later lists on its own and never takes
// the row; a pin lists its entry as a row, it does not take a long line's.
func (n *lineNode) next() *lineNode {
	var first, pinned, best *lineNode
	for _, k := range n.kids {
		if k.long() {
			if first == nil || k.reach[LineTurns-1] < first.reach[LineTurns-1] {
				first = k
			}
			continue
		}
		if k.pinned && pinned == nil {
			pinned = k
		}
		if best == nil || k.depth > best.depth || k.depth == best.depth && k.latest.After(best.latest) {
			best = k
		}
	}
	return cmp.Or(first, pinned, best)
}

// lineSet collects the marks of one tree's entries, indexed like stops.
type lineSet struct {
	stops []kernel.BranchID
	marks map[kernel.BranchID]lineMark
}

// line lists n's subtree as line key starting at n and marks its primary;
// titled names it after its first turn.
func (s lineSet) line(n *lineNode, key string, titled bool) {
	s.assign(n, key)
	var (
		title     string
		firstNo   int64
		firstBr   kernel.BranchID
		firstSrc  wire.TitleSource
		primaryBr kernel.BranchID
	)
	for at := n; at != nil; at = at.next() {
		if titled && firstNo == 0 && at.turn {
			title, firstNo, firstBr, firstSrc = at.title, at.no, at.turnBranch, at.turnSource
		}
		if at.stop >= 0 {
			primaryBr = s.stops[at.stop]
			m := s.marks[primaryBr]
			m.primary, m.title = true, title
			m.firstTurnNo, m.firstTurnBranch, m.firstTurnSource = firstNo, firstBr, firstSrc
			s.marks[primaryBr] = m
			break
		}
	}
	if titled && firstNo != 0 {
		for b, m := range s.marks {
			if m.group == key {
				m.firstTurnNo, m.firstTurnBranch, m.firstTurnSource, m.primaryBranch = firstNo, firstBr, firstSrc, primaryBr
				s.marks[b] = m
			}
		}
	}
}

// assign puts n's subtree in line key, but every deep child that does not
// continue it starts a line of its own: keyed by the entry when it is one,
// else by its first message number.
func (s lineSet) assign(n *lineNode, key string) {
	if n.stop >= 0 {
		s.marks[s.stops[n.stop]] = lineMark{group: key}
		return
	}
	next := n.next()
	for _, k := range n.kids {
		switch {
		case k == next || !k.deep():
			s.assign(k, key)
		case k.stop >= 0:
			s.line(k, string(s.stops[k.stop]), true)
		default:
			s.line(k, strconv.FormatInt(k.no, 10), true)
		}
	}
}
