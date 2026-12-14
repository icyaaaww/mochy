package domain

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// treeFixture builds a TreeMap and its logs; nodes are numbered in the
// order they are added, the order they would commit in.
type treeFixture struct {
	t    *testing.T
	rows []MapRow
	logs map[kernel.BranchID][]LogEntry
	idx  []IndexNode
	nos  map[kernel.NodeID]int64
	next int64
}

func newTreeFixture(t *testing.T) *treeFixture {
	f := &treeFixture{t: t, logs: map[kernel.BranchID][]LogEntry{}, nos: map[kernel.NodeID]int64{}}
	f.branch("main", "", NodeRef{}, wire.BranchUser)
	return f
}

func (f *treeFixture) branch(b, parent kernel.BranchID, at NodeRef, kind BranchKind) {
	var g wire.Entry = wire.Root{}
	if parent != "" {
		g = wire.Forked{Parent: parent, At: at, Kind: kind}
	}
	f.rows = append(f.rows, MapRow{BranchRow: BranchRow{Tree: "t", Branch: b, Parent: parent, ForkAt: at, Kind: kind}, Head: 1})
	f.put(b, g, 0)
}

func (f *treeFixture) put(b kernel.BranchID, e wire.Entry, no int64) {
	raw, err := wire.Encode(e)
	if err != nil {
		f.t.Fatal(err)
	}
	seq := kernel.Seq(len(f.logs[b]) + 1)
	f.logs[b] = append(f.logs[b], LogEntry{Seq: seq, No: no, At: time.Unix(int64(seq), 0), Raw: raw})
	for i := range f.rows {
		if f.rows[i].Branch == b {
			f.rows[i].Head = seq
		}
	}
}

// add appends a node and returns its ref.
func (f *treeFixture) add(b kernel.BranchID, n wire.Node) NodeRef {
	f.next++
	f.nos[n.ID] = f.next
	f.put(b, n, f.next)
	r := NodeRef{Branch: b, Seq: kernel.Seq(len(f.logs[b]))}
	f.idx = append(f.idx, IndexNode{Ref: r, No: f.next, Role: n.Role})
	return r
}

func (f *treeFixture) del(b kernel.BranchID) {
	for i := range f.rows {
		if f.rows[i].Branch == b {
			f.rows[i].Deleted = true
		}
	}
}

func (f *treeFixture) treeRows() map[kernel.NodeID]Row {
	tree, err := NewTreeMap("t", f.rows).LiveTree()
	if err != nil {
		f.t.Fatal(err)
	}
	rows, err := tree.TreeRows(f.logs)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[kernel.NodeID]Row{}
	for _, r := range rows {
		out[r.Node.ID] = r
	}
	return out
}

func asst(id, s string) wire.Node {
	return wire.Node{ID: kernel.NodeID(id), Role: wire.RoleAssistant, Parts: wire.Parts{wire.Text{Text: s}}}
}

func total(r Row) int {
	if r.Siblings == nil {
		return 0
	}
	return r.Siblings.Total
}

// Port of TestRepos_RootEditBranchProducesUserBranchOptions: a fork at the
// genesis gives both root users <1/2>.
func TestRootEditGivesBothRootUsersOptions(t *testing.T) {
	f := newTreeFixture(t)
	f.add("main", text("first", "first"))
	f.branch("edit", "main", ref("main", 1), wire.BranchUser)
	f.add("edit", text("edited", "edited"))
	rows := f.treeRows()
	for _, id := range []kernel.NodeID{"first", "edited"} {
		r := rows[id]
		if total(r) != 2 || !r.StartsBranch || r.ParentNo != 0 {
			t.Errorf("%s: %+v siblings %+v", id, r, r.Siblings)
		}
	}
	if rows["edited"].Siblings.Current != 2 || rows["edited"].Branch != "edit" {
		t.Errorf("edited: %+v", rows["edited"].Siblings)
	}
}

// Port of TestRepos_EmptyRetryBranchBacktracksFromParentMessage: a retry
// of a user question gives the user no options and the answers <1/2>.
func TestRetryGivesTheAnswersOptions(t *testing.T) {
	f := newTreeFixture(t)
	q := f.add("main", text("q", "question"))
	f.add("main", asst("a1", "one"))
	f.branch("retry", "main", q, wire.BranchUser)
	f.add("retry", asst("a2", "two"))
	rows := f.treeRows()
	if total(rows["q"]) != 0 || rows["q"].StartsBranch {
		t.Errorf("user: %+v", rows["q"].Siblings)
	}
	for _, id := range []kernel.NodeID{"a1", "a2"} {
		if r := rows[id]; total(r) != 2 || r.ParentNo != f.nos["q"] {
			t.Errorf("%s: parent %d siblings %+v", id, r.ParentNo, r.Siblings)
		}
	}
}

// referenceRows computes LiveTree.rows directly from the specification
// (backwards scan up ForkAt chains and linear live-path scan) as an oracle.
func referenceRows(t *testing.T, m TreeMap, live []kernel.BranchID, idx []IndexNode) []Row {
	t.Helper()
	paths := map[kernel.BranchID]Path{}
	cover := map[kernel.BranchID]kernel.Seq{}
	for _, b := range live {
		p, err := m.Path(b)
		if err != nil {
			t.Fatal(err)
		}
		paths[b] = p
		for _, pr := range p {
			cover[pr.Branch] = max(cover[pr.Branch], pr.UpTo)
		}
	}
	byBranch := map[kernel.BranchID][]IndexNode{}
	for _, n := range idx {
		if n.Ref.Seq <= cover[n.Ref.Branch] {
			byBranch[n.Ref.Branch] = append(byBranch[n.Ref.Branch], n)
		}
	}
	for _, ns := range byBranch {
		slices.SortFunc(ns, func(a, c IndexNode) int { return cmp.Compare(a.Ref.Seq, c.Ref.Seq) })
	}
	visAt := func(r NodeRef) int64 {
		for range len(m.Rows) + 1 {
			ns := byBranch[r.Branch]
			for i := len(ns) - 1; i >= 0; i-- {
				if ns[i].Ref.Seq <= r.Seq && visible(ns[i].Role) {
					return ns[i].No
				}
			}
			row, ok := m.Rows[r.Branch]
			if !ok || row.Parent == "" {
				return 0
			}
			r = row.ForkAt
		}
		return 0
	}
	shown := func(r NodeRef) kernel.BranchID {
		if _, ok := paths[r.Branch]; ok {
			return r.Branch
		}
		for _, b := range live {
			if _, ok := paths[b].Ord(r); ok {
				return b
			}
		}
		return r.Branch
	}
	var out []Row
	for b, ns := range byBranch {
		for _, n := range ns {
			if !visible(n.Role) {
				continue
			}
			out = append(out, Row{
				No:       n.No,
				ParentNo: visAt(NodeRef{Branch: b, Seq: n.Ref.Seq - 1}),
				Ref:      n.Ref,
				Branch:   shown(n.Ref),
				Node:     wire.Node{Role: n.Role},
			})
		}
	}
	slices.SortFunc(out, func(a, b Row) int { return cmp.Compare(a.No, b.No) })
	setSiblings(out)
	return out
}

// Single-pass row building matches the specification byte-for-byte across
// consecutive hidden injections, forks across empty and all-hidden ancestor
// chains, root genesis forks, soft-deleted ancestors with stepped live
// coverage, and scrambled message numbers.
func TestTreeRowsEquivalenceOnHiddenAndForkEdges(t *testing.T) {
	t.Run("explicit boundary topology", func(t *testing.T) {
		f := newTreeFixture(t)
		// Leading consecutive hidden injections before first visible node.
		f.add("main", inj("h0"))
		f.add("main", inj("h1"))
		u1 := f.add("main", text("u1", "first"))
		// Consecutive hidden injections between visible nodes.
		f.add("main", inj("h2"))
		h3 := f.add("main", inj("h3"))
		a1 := f.add("main", asst("a1", "reply"))
		f.add("main", text("u2", "tail-only"))

		// Multi-layer chain: all-hidden branch -> empty branch -> visible leaf.
		f.branch("mid-hidden", "main", h3, wire.BranchUser)
		mh1 := f.add("mid-hidden", inj("mh1"))
		mh2 := f.add("mid-hidden", inj("mh2"))
		_ = mh1
		f.branch("mid-empty", "mid-hidden", mh2, wire.BranchUser)
		f.branch("leaf-after-hidden", "mid-empty", ref("mid-empty", 1), wire.BranchUser)
		f.add("leaf-after-hidden", asst("a-alt", "alt reply"))

		// Root edit forked from a deep descendant at genesis (Seq 1).
		f.branch("root-edit", "leaf-after-hidden", ref("main", 1), wire.BranchUser)
		f.add("root-edit", inj("re-h"))
		f.add("root-edit", text("u-root-2", "second root"))

		// Soft-delete main and mid-hidden while two live branches cover main
		// to different depths (u1 vs a1).
		f.branch("early-live", "main", u1, wire.BranchUser)
		f.add("early-live", asst("a-early", "early"))
		f.branch("zzz-deep-live", "main", a1, wire.BranchUser)
		f.add("zzz-deep-live", text("u-deep", "deep"))
		f.del("main")
		f.del("mid-hidden")
		f.del("mid-empty")

		// Scramble message numbers to ensure Seq order, not No monotonicity, drives ParentNo.
		perm := []int64{90, 12, 77, 5, 44, 3, 88, 21, 65, 19, 102, 7, 55, 31}
		for i := range f.idx {
			f.idx[i].No = perm[i%len(perm)]*100 + int64(i+1)
		}

		m := NewTreeMap("t", f.rows)
		live := m.liveUsers()
		x, err := newLiveTree(m, live)
		if err != nil {
			t.Fatal(err)
		}
		x.index(f.idx)
		got := x.rows()
		want := referenceRows(t, m, live, f.idx)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("rows mismatch:\ngot:  %+v\nwant: %+v", got, want)
		}
	})

	t.Run("all-hidden tree returns nil", func(t *testing.T) {
		f := newTreeFixture(t)
		f.add("main", inj("h1"))
		f.add("main", inj("h2"))
		m := NewTreeMap("t", f.rows)
		live := m.liveUsers()
		x, err := newLiveTree(m, live)
		if err != nil {
			t.Fatal(err)
		}
		x.index(f.idx)
		if got := x.rows(); got != nil {
			t.Fatalf("expected nil rows for all-hidden tree, got %+v", got)
		}
	})

	t.Run("randomized multi-branch trees", func(t *testing.T) {
		rng := rand.New(rand.NewPCG(42, 20261111))
		roles := []wire.Role{wire.RoleUser, wire.RoleAssistant, wire.RoleInjection}
		for trial := range 40 {
			var mapRows []MapRow
			var idx []IndexNode
			heads := map[kernel.BranchID]kernel.Seq{"b00": 1}
			branches := []kernel.BranchID{"b00"}
			mapRows = append(mapRows, MapRow{BranchRow: BranchRow{Tree: "t", Branch: "b00", Kind: wire.BranchUser}, Head: 1})

			nextID := 1
			addNodes := func(b kernel.BranchID, count int) {
				for range count {
					heads[b]++
					role := roles[rng.IntN(len(roles))]
					no := int64(rng.IntN(5000))*100 + int64(nextID)
					nextID++
					idx = append(idx, IndexNode{Ref: NodeRef{Branch: b, Seq: heads[b]}, No: no, Role: role})
				}
				for i := range mapRows {
					if mapRows[i].Branch == b {
						mapRows[i].Head = heads[b]
					}
				}
			}
			addNodes("b00", rng.IntN(12))

			numBranches := 2 + rng.IntN(15)
			for bi := 1; bi < numBranches; bi++ {
				name := kernel.BranchID(fmt.Sprintf("b%02d", bi))
				parent := branches[rng.IntN(len(branches))]
				var forkAt NodeRef
				if rng.IntN(5) == 0 {
					forkAt = NodeRef{Branch: "b00", Seq: 1} // root genesis fork
				} else {
					forkAt = NodeRef{Branch: parent, Seq: 1 + kernel.Seq(rng.IntN(int(heads[parent])))}
				}
				heads[name] = 1
				mapRows = append(mapRows, MapRow{
					BranchRow: BranchRow{Tree: "t", Branch: name, Parent: parent, ForkAt: forkAt, Kind: wire.BranchUser},
					Head:      1,
				})
				branches = append(branches, name)
				addNodes(name, rng.IntN(10))
			}
			// Soft-delete a random subset while keeping at least one live branch.
			liveKept := branches[len(branches)-1]
			for i := range mapRows {
				if mapRows[i].Branch != liveKept && rng.IntN(3) == 0 {
					mapRows[i].Deleted = true
				}
			}
			rng.Shuffle(len(idx), func(i, j int) { idx[i], idx[j] = idx[j], idx[i] })

			m := NewTreeMap("t", mapRows)
			live := m.liveUsers()
			x, err := newLiveTree(m, live)
			if err != nil {
				t.Fatalf("trial %d: %v", trial, err)
			}
			x.index(idx)
			got := x.rows()
			want := referenceRows(t, m, live, idx)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("trial %d mismatch:\ngot:  %+v\nwant: %+v", trial, got, want)
			}
		}
	})
}

func TestTreeRowsLinearScaling(t *testing.T) {
	const size = 10000
	m := NewTreeMap("t", []MapRow{
		{BranchRow: BranchRow{Tree: "t", Branch: "root", Kind: wire.BranchUser}, Head: kernel.Seq(size + 1), Deleted: true},
		{BranchRow: BranchRow{Tree: "t", Branch: "early", Parent: "root", ForkAt: NodeRef{Branch: "root", Seq: 500}, Kind: wire.BranchUser}, Head: 2},
		{BranchRow: BranchRow{Tree: "t", Branch: "main", Parent: "root", ForkAt: NodeRef{Branch: "root", Seq: kernel.Seq(size + 1)}, Kind: wire.BranchUser}, Head: 2},
	})
	live := m.liveUsers()
	x, err := newLiveTree(m, live)
	if err != nil {
		t.Fatal(err)
	}
	idx := make([]IndexNode, 0, size+2)
	wantVisible := 0
	for i := range size {
		role := wire.RoleUser
		if i%5 == 2 {
			role = wire.RoleInjection
		} else {
			wantVisible++
		}
		idx = append(idx, IndexNode{Ref: NodeRef{Branch: "root", Seq: kernel.Seq(i + 2)}, No: int64(i + 1), Role: role})
	}
	idx = append(idx,
		IndexNode{Ref: NodeRef{Branch: "early", Seq: 2}, No: int64(size + 1), Role: wire.RoleAssistant},
		IndexNode{Ref: NodeRef{Branch: "main", Seq: 2}, No: int64(size + 2), Role: wire.RoleAssistant},
	)
	wantVisible += 2
	x.index(idx)

	start := time.Now()
	rows := x.rows()
	elapsed := time.Since(start)
	if len(rows) != wantVisible {
		t.Fatalf("len(rows) = %d, want %d", len(rows), wantVisible)
	}
	if rows[0].ParentNo != 0 || rows[0].Branch != "early" || rows[len(rows)-1].Branch != "main" {
		t.Fatalf("unexpected endpoints: first=%+v last=%+v", rows[0], rows[len(rows)-1])
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("building %d rows took %v; expected linear single-pass execution", len(rows), elapsed)
	}
}

func BenchmarkTreeRows(b *testing.B) {
	for _, size := range []int{1000, 5000, 10000, 20000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			m := NewTreeMap("t", []MapRow{{BranchRow: BranchRow{Tree: "t", Branch: "root", Kind: wire.BranchUser}, Head: kernel.Seq(size + 1)}})
			x, err := newLiveTree(m, []kernel.BranchID{"root"})
			if err != nil {
				b.Fatal(err)
			}
			idx := make([]IndexNode, size)
			for i := range idx {
				idx[i] = IndexNode{Ref: NodeRef{Branch: "root", Seq: kernel.Seq(i + 2)}, No: int64(i + 1), Role: wire.RoleUser}
			}
			x.index(idx)
			for b.Loop() {
				_ = x.rows()
			}
		})
	}
}
