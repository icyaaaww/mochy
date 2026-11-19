package domain

import (
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// History is one branch's whole visible path, ancestors included, in path
// order, with the sibling options computed over the tree. ContextStart is
// the No of the first row after the branch's segment in effect, the first
// message the model still sees raw (old ContextStart); 0 when there is
// none.
type History struct {
	Rows         []Row
	ContextStart int64
}

// BranchHistory is the history of b. logs[p] holds, for each prefix p of
// b's path, p's entries from seq 1 through the prefix's UpTo; idx is the
// node index of the tree. Only the path's bodies are read: the siblings
// come from the index. A delegate branch reads as part of the tree for
// itself. A missing or deleted b is ErrBranchDeleted.
func BranchHistory(m TreeMap, logs map[kernel.BranchID][]LogEntry, idx []IndexNode, b kernel.BranchID) (History, error) {
	r, ok := m.Rows[b]
	if !ok || r.Deleted {
		return History{}, ErrBranchDeleted
	}
	live := m.liveUsers()
	if !slices.Contains(live, b) {
		live = append(live, b)
		slices.Sort(live)
	}
	x, err := newLiveTree(m, live)
	if err != nil {
		return History{}, err
	}
	x.index(idx)
	path := x.paths[b]
	bodies := map[NodeRef]bodyNode{}
	for _, pr := range path {
		if err := decodeNodes(pr.Branch, logs[pr.Branch], pr.UpTo, bodies); err != nil {
			return History{}, err
		}
	}
	var h History
	for _, row := range x.rows() {
		if _, on := path.Ord(row.Ref); on {
			h.Rows = append(h.Rows, row)
		}
	}
	if err := fill(h.Rows, bodies); err != nil {
		return History{}, err
	}
	slices.SortFunc(h.Rows, func(a, c Row) int {
		oa, _ := path.Ord(a.Ref)
		oc, _ := path.Ord(c.Ref)
		return oa.Compare(oc)
	})
	upTo, ok, err := segmentEnd(path, logs[b])
	if err != nil || !ok {
		return h, err
	}
	for _, row := range h.Rows {
		if o, _ := path.Ord(row.Ref); o.Compare(upTo) > 0 {
			h.ContextStart = row.No
			break
		}
	}
	return h, nil
}

// segmentEnd is where the segment in effect ends: the UpTo of b's last
// Segment entry.
func segmentEnd(path Path, own []LogEntry) (PathOrd, bool, error) {
	for i := len(own) - 1; i >= 0; i-- {
		e, err := wire.Upcast(own[i].Raw)
		if err != nil {
			return PathOrd{}, false, err
		}
		if s, ok := e.(wire.Segment); ok {
			o, on := path.Ord(s.UpTo)
			return o, on, nil
		}
	}
	return PathOrd{}, false, nil
}
