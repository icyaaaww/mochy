package domain

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// fullGraph keeps every own message of every branch: the old grouping's
// view of the tree, against which the line graph is checked.
func fullGraph(tree map[kernel.BranchID]Entry) *lineGraph {
	g := newLineGraph(tree)
	for b, e := range tree {
		var all []int64
		for _, s := range e.Spans {
			for no := s.From; no <= s.To; no++ {
				all = append(all, no)
			}
		}
		if len(all) > 0 {
			g.kept[b] = all
		}
	}
	return g
}

// The line graph leaves out messages; on random trees it groups exactly
// as the graph holding every message does.
func TestLineGraphGroupsAsTheFullTree(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 500 {
		tr := newMsgTree()
		for range 1 + r.IntN(40) {
			parent := int64(r.IntN(int(tr.next)))
			switch r.IntN(4) {
			case 0, 1:
				tr.add(parent, "user", true)
			case 2:
				tr.reply(parent)
			default:
				tr.notice(parent)
			}
		}
		entries := make([]entry, 1+r.IntN(6))
		for j := range entries {
			entries[j] = entry{end: int64(r.IntN(int(tr.next))), minutes: r.IntN(5), pinned: r.IntN(6) == 0, agent: r.IntN(8) == 0}
		}
		rows, _ := tr.build(t, entries...)
		var stops []kernel.BranchID
		for _, b := range slices.Sorted(maps.Keys(rows)) {
			if e := rows[b]; e.Listed && e.Origin != OriginDelegation {
				stops = append(stops, b)
			}
		}
		if len(stops) == 0 {
			continue
		}
		got, want := marksOn(rows, stops, newLineGraph(rows)), marksOn(rows, stops, fullGraph(rows))
		for _, b := range stops {
			if got[b] != want[b] {
				t.Fatalf("case %d entries %+v: %s got %+v, want %+v", i, entries, b, got[b], want[b])
			}
		}
	}
}
