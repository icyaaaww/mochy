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
// none. InstructionsHash is the hex sha256 of the effective system
// instructions folded from the latest ContextEpoch and subsequent
// ContextDelta nodes on the path, or empty when the branch has no Epoch.
type History struct {
	Rows             []Row
	ContextStart     int64
	InstructionsHash string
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
	h.InstructionsHash = activeInstructionsHash(path, bodies)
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

// InstructionsHashScan folds the active instructions_hash by scanning committed
// nodes backwards from newest to oldest. A ContextDelta only applies when an
// older ContextEpoch exists on the path; Done becomes true as soon as the
// latest ContextEpoch is reached.
type InstructionsHashScan struct {
	deltaHash string
	haveDelta bool
	hash      string
	done      bool
}

// Step consumes the next older node on the path and reports whether scanning
// can stop (the latest ContextEpoch has been resolved).
func (s *InstructionsHashScan) Step(n wire.Node) bool {
	if s.done || n.Superseded || n.Role != wire.RoleInjection {
		return s.done
	}
	if n.ContextEpoch != nil {
		if s.haveDelta {
			s.hash = s.deltaHash
		} else {
			s.hash, _ = n.InstructionsHash()
		}
		s.done = true
		return true
	}
	if !s.haveDelta && n.ContextDelta != nil {
		if h, set := n.InstructionsHash(); set {
			s.deltaHash, s.haveDelta = h, true
		}
	}
	return false
}

// Hash returns the resolved instructions hash, or "" when no ContextEpoch was seen.
func (s *InstructionsHashScan) Hash() string { return s.hash }

// activeInstructionsHash resolves the effective instructions hash on path via
// InstructionsHashScan. Returns "" when the path has no ContextEpoch.
func activeInstructionsHash(path Path, bodies map[NodeRef]bodyNode) string {
	var scan InstructionsHashScan
	for i := len(path) - 1; i >= 0; i-- {
		pr := path[i]
		for seq := pr.UpTo; seq >= 1; seq-- {
			bn, ok := bodies[NodeRef{Branch: pr.Branch, Seq: seq}]
			if !ok {
				continue
			}
			if scan.Step(bn.node) {
				return scan.Hash()
			}
		}
	}
	return scan.Hash()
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
