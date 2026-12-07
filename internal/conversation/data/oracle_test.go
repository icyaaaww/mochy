package data_test

import (
	"cmp"
	"slices"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// The oracle is the history algorithm as it was when every branch body of
// the tree was read: decode every live path's entries, build every row,
// keep the requested path. The equality test holds the index-backed reads
// to it.

type oracleNode struct {
	seq     kernel.Seq
	no      int64
	row     domain.Row
	visible bool
}

type oracle struct {
	m     domain.TreeMap
	live  []kernel.BranchID
	paths map[kernel.BranchID]domain.Path
	nodes map[kernel.BranchID][]oracleNode
}

func liveUsersOf(m domain.TreeMap) []kernel.BranchID {
	var out []kernel.BranchID
	for b, r := range m.Rows {
		if !r.Deleted && r.Kind == wire.BranchUser {
			out = append(out, b)
		}
	}
	slices.Sort(out)
	return out
}

func newOracle(m domain.TreeMap, logs map[kernel.BranchID][]domain.LogEntry, live []kernel.BranchID) (oracle, error) {
	x := oracle{m: m, live: live, paths: map[kernel.BranchID]domain.Path{}, nodes: map[kernel.BranchID][]oracleNode{}}
	cover := map[kernel.BranchID]kernel.Seq{}
	for _, b := range live {
		p, err := m.Path(b)
		if err != nil {
			return oracle{}, err
		}
		x.paths[b] = p
		for _, pr := range p {
			cover[pr.Branch] = max(cover[pr.Branch], pr.UpTo)
		}
	}
	for b, upTo := range cover {
		for _, le := range logs[b][:upTo] {
			e, err := wire.Upcast(le.Raw)
			if err != nil {
				return oracle{}, err
			}
			if n, ok := e.(wire.Node); ok {
				x.nodes[b] = append(x.nodes[b], oracleNode{seq: le.Seq, no: le.No, visible: n.Role != wire.RoleInjection,
					row: domain.Row{No: le.No, Ref: domain.NodeRef{Branch: b, Seq: le.Seq}, At: le.At, Node: n}})
			}
		}
	}
	return x, nil
}

func (x oracle) visibleAt(r domain.NodeRef) int64 {
	for range len(x.m.Rows) + 1 {
		ns := x.nodes[r.Branch]
		for i := len(ns) - 1; i >= 0; i-- {
			if ns[i].seq <= r.Seq && ns[i].visible {
				return ns[i].no
			}
		}
		row, ok := x.m.Rows[r.Branch]
		if !ok || row.Parent == "" {
			return 0
		}
		r = row.ForkAt
	}
	return 0
}

func (x oracle) shownOn(r domain.NodeRef) kernel.BranchID {
	if _, ok := x.paths[r.Branch]; ok {
		return r.Branch
	}
	for _, b := range x.live {
		if _, ok := x.paths[b].Ord(r); ok {
			return b
		}
	}
	return r.Branch
}

func (x oracle) rows() []domain.Row {
	var rows []domain.Row
	for b, ns := range x.nodes {
		for _, n := range ns {
			if !n.visible {
				continue
			}
			row := n.row
			row.ParentNo = x.visibleAt(domain.NodeRef{Branch: b, Seq: n.seq - 1})
			row.Branch = x.shownOn(row.Ref)
			rows = append(rows, row)
		}
	}
	slices.SortFunc(rows, func(a, b domain.Row) int { return cmp.Compare(a.No, b.No) })
	type key struct {
		parent int64
		role   wire.Role
	}
	groups := map[key][]int{}
	children := map[int64]int{}
	for i, r := range rows {
		k := key{r.ParentNo, r.Node.Role}
		groups[k] = append(groups[k], i)
		children[r.ParentNo]++
	}
	for k, idx := range groups {
		if children[k.parent] <= 1 {
			continue
		}
		opts := make([]domain.SiblingOption, len(idx))
		for j, i := range idx {
			opts[j] = domain.SiblingOption{No: rows[i].No, Branch: rows[i].Branch}
		}
		for j, i := range idx {
			rows[i].Siblings = &domain.Siblings{Current: j + 1, Total: len(idx), Options: opts}
			rows[i].StartsBranch = true
		}
	}
	return rows
}

func oracleTreeRows(m domain.TreeMap, logs map[kernel.BranchID][]domain.LogEntry) ([]domain.Row, error) {
	x, err := newOracle(m, logs, liveUsersOf(m))
	if err != nil {
		return nil, err
	}
	return x.rows(), nil
}

func oracleHistory(m domain.TreeMap, logs map[kernel.BranchID][]domain.LogEntry, b kernel.BranchID) (domain.History, error) {
	r, ok := m.Rows[b]
	if !ok || r.Deleted {
		return domain.History{}, domain.ErrBranchDeleted
	}
	live := liveUsersOf(m)
	if !slices.Contains(live, b) {
		live = append(live, b)
		slices.Sort(live)
	}
	x, err := newOracle(m, logs, live)
	if err != nil {
		return domain.History{}, err
	}
	path := x.paths[b]
	var h domain.History
	for _, row := range x.rows() {
		if _, on := path.Ord(row.Ref); on {
			h.Rows = append(h.Rows, row)
		}
	}
	slices.SortFunc(h.Rows, func(a, c domain.Row) int {
		oa, _ := path.Ord(a.Ref)
		oc, _ := path.Ord(c.Ref)
		return oa.Compare(oc)
	})
	own := logs[b]
	for i := len(own) - 1; i >= 0; i-- {
		e, err := wire.Upcast(own[i].Raw)
		if err != nil {
			return domain.History{}, err
		}
		s, ok := e.(wire.Segment)
		if !ok {
			continue
		}
		upTo, on := path.Ord(s.UpTo)
		if !on {
			break
		}
		for _, row := range h.Rows {
			if o, _ := path.Ord(row.Ref); o.Compare(upTo) > 0 {
				h.ContextStart = row.No
				h.ContextSummary = s.Summary
				break
			}
		}
		break
	}
	return h, nil
}
