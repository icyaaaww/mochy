package domain

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// A delegate fork taken while its parent's last closed entry is a context
// entry that carries no message number publishes, as its BranchForked
// fact, the last numbered node at or before that entry: ForkAt and AtNo
// stay one message, AtNo the number of ForkAt. When the parent is a retry
// that has no numbered node of its own before that entry, the fact's
// ForkAt is the node on the retry's own parent the retry grew from, so
// ForkAt.Branch is not the fact's Parent. These tests pin how the fold
// reads facts of that shape.

// nativeIDs names the four branches of the fixture.
type nativeIDs struct{ root, retry, delegate, user kernel.BranchID }

// nativeOrders are the two branch-ID orders: map walks and the sorted
// stops of grouping must not depend on which one a tree happens to have.
var nativeOrders = []struct {
	name string
	ids  nativeIDs
}{
	{"ascending", nativeIDs{root: "b0", retry: "b1", delegate: "b2", user: "b3"}},
	{"descending", nativeIDs{root: "b3", retry: "b2", delegate: "b1", user: "b0"}},
}

// nativeSim folds facts with real branch seqs: a branch's seq 1 is its
// genesis, so its first node is at seq 2. Message numbers are tree-wide,
// in commit order, as conversation assigns them.
type nativeSim struct {
	*sim
	head map[kernel.BranchID]kernel.Seq
}

func newNativeSim(t *testing.T) *nativeSim {
	return &nativeSim{sim: newSim(t), head: map[kernel.BranchID]kernel.Seq{}}
}

// forkAt folds a BranchForked fact; parent "" is a tree root.
func (s *nativeSim) forkAt(b, parent kernel.BranchID, at wire.NodeRef, atNo int64, origin Origin) {
	s.t.Helper()
	f := BranchForked{Branch: b, Owner: "alice", Tree: "t", Parent: parent, ForkAt: at, AtNo: atNo, Origin: origin, At: t0}
	if origin == OriginDelegation {
		f.Spawn = &Spawn{ParentTree: "t", ParentBranch: parent, RootTree: "t", Depth: 1, Task: "look it up"}
	}
	s.fold(f)
	s.head[b] = 1
}

// skip takes a branch seq with no message number and no fact: a native
// context entry. It returns the entry's ref.
func (s *nativeSim) skip(b kernel.BranchID) wire.NodeRef {
	s.head[b]++
	return wire.NodeRef{Branch: b, Seq: s.head[b]}
}

// node commits one message and returns its ref and number. A user node is
// a turn; an injection is hidden.
func (s *nativeSim) node(b kernel.BranchID, role wire.Role, who *Responder) (wire.NodeRef, int64) {
	s.t.Helper()
	s.no++
	s.head[b]++
	n := wire.CommittedNode{No: s.no, Role: role, Visible: role != wire.RoleInjection, Turn: role == wire.RoleUser,
		Responder: published(who)}
	if n.Turn {
		n.Preview = fmt.Sprintf("q%d", s.no)
	}
	s.fold(MessageCommitted{Branch: b, Head: s.head[b], At: t0.Add(time.Duration(s.no) * time.Second),
		Nodes: []wire.CommittedNode{n}})
	return wire.NodeRef{Branch: b, Seq: s.head[b]}, s.no
}

// round commits a user turn and a reply; it returns the user node.
func (s *nativeSim) round(b kernel.BranchID, who *Responder) (wire.NodeRef, int64) {
	s.t.Helper()
	ref, no := s.node(b, wire.RoleUser, nil)
	s.node(b, wire.RoleAssistant, who)
	return ref, no
}

// checkLineGraphIsATree fails unless every message of the tree's line
// graph hangs under the root exactly once: no message is its own parent
// and none sits on a loop cut off from the root.
func checkLineGraphIsATree(t *testing.T, tree map[kernel.BranchID]Entry) {
	t.Helper()
	g := newLineGraph(tree)
	for b, e := range tree {
		// Each entry's end, found the way grouping finds it.
		switch {
		case e.MaxNo > 0:
			g.node(b, e.MaxNo)
		case e.ForkNo != 0:
			g.node(e.ForkAt.Branch, e.ForkNo)
		}
		for _, no := range g.kept[b] {
			g.node(b, no)
		}
	}
	seen := map[*lineNode]bool{}
	var walk func(n *lineNode) bool
	walk = func(n *lineNode) bool {
		if seen[n] {
			t.Errorf("message %d is reached twice from the root", n.no)
			return false
		}
		seen[n] = true
		for _, k := range n.kids {
			if !walk(k) {
				return false
			}
		}
		return true
	}
	walk(g.root)
	for no, n := range g.nodes {
		if !seen[n] {
			t.Errorf("message %d does not hang under the root", no)
		}
	}
}

func TestDelegateForkFromRetryAnchorsOnTheRetrysForkPoint(t *testing.T) {
	root := chat("root-model")
	cases := []struct {
		name string
		// regen is the user turn of root the retry regenerates.
		regen int
		// inherited is what the delegate inherits: the root's replies at
		// or before that turn, never the retry's own.
		inherited []ResponderMark
	}{
		{"first user turn", 1, nil},
		{"second user turn", 2, []ResponderMark{{No: 2, Responder: *root}}},
	}
	for _, o := range nativeOrders {
		for _, c := range cases {
			t.Run(o.name+"/"+c.name, func(t *testing.T) {
				id := o.ids
				s := newNativeSim(t)
				s.forkAt(id.root, "", wire.NodeRef{}, 0, OriginUser)
				var turns []wire.NodeRef
				var turnNos []int64
				for range 4 {
					ref, no := s.round(id.root, root)
					turns, turnNos = append(turns, ref), append(turnNos, no)
				}
				regenAt, regenNo := turns[c.regen-1], turnNos[c.regen-1]

				// The retry: genesis, a native context entry at seq 2, then
				// the reply that calls the delegate, its call still open.
				s.forkAt(id.retry, id.root, regenAt, regenNo, OriginUser)
				s.fold(PinSet{Branch: id.retry, Pinned: true})
				if epoch := s.skip(id.retry); epoch.Seq != 2 {
					t.Fatalf("context entry at %+v, want seq 2", epoch)
				}
				s.node(id.retry, wire.RoleAssistant, chat("retry-model"))

				// The delegate's fact names root's node with its own number.
				s.forkAt(id.delegate, id.retry, regenAt, regenNo, OriginDelegation)
				d := s.rows[id.delegate]
				if d.Parent != id.retry || d.ForkAt != regenAt || d.ForkNo != regenNo {
					t.Fatalf("delegate row %+v, want parent %s fork %+v/%d", d, id.retry, regenAt, regenNo)
				}
				if !slices.Equal(d.Inherited, c.inherited) {
					t.Errorf("delegate inherited %+v, want %+v", d.Inherited, c.inherited)
				}
				if got := PathEnd(d); got != regenNo {
					t.Errorf("empty delegate path end %d, want %d", got, regenNo)
				}
				// A new delegate turns no leaf into a non-leaf: it grows
				// from root's node, which is neither root's nor the retry's
				// tail, and with nothing of its own it is not listed.
				s.want(id.root, id.retry)
				checkLineGraphIsATree(t, s.rows)

				_, task := s.round(id.delegate, writer("delegate-model"))
				tail, reply := wire.NodeRef{Branch: id.delegate, Seq: s.head[id.delegate]}, task+1
				if got := PathEnd(s.rows[id.delegate]); got != reply {
					t.Errorf("delegate path end %d, want %d", got, reply)
				}
				s.want(id.root, id.retry, id.delegate)

				// The user continues inside the delegate from its tail.
				s.forkAt(id.user, id.delegate, tail, reply, OriginUser)
				u := s.rows[id.user]
				wantInh := append(slices.Clone(c.inherited), ResponderMark{No: reply, Responder: *writer("delegate-model")})
				if !slices.Equal(u.Inherited, wantInh) {
					t.Errorf("user fork inherited %+v, want %+v", u.Inherited, wantInh)
				}
				if got := PathEnd(u); got != reply {
					t.Errorf("empty user fork path end %d, want %d", got, reply)
				}
				_, q := s.round(id.user, chat("user-model"))
				if got := PathEnd(s.rows[id.user]); got != q+1 {
					t.Errorf("user fork path end %d, want %d", got, q+1)
				}
				// The delegate's tail now has a child, so it is no leaf.
				s.want(id.root, id.retry, id.user)
				checkLineGraphIsATree(t, s.rows)
				if g := s.rows[id.delegate].Group; g != "" {
					t.Errorf("delegate keeps line %q, want none", g)
				}
				if got, want := Responders(s.rows[id.user]),
					append(responders(c.inherited), *writer("delegate-model"), *chat("user-model")); !slices.Equal(got, want) {
					t.Errorf("user fork responders %+v, want %+v", got, want)
				}
			})
		}
	}
}

func responders(ms []ResponderMark) []Responder {
	var out []Responder
	for _, m := range ms {
		out = append(out, m.Responder)
	}
	return out
}

// nativeGroupTree builds root with four rounds, a pinned retry of root's
// first user turn, a delegate taken from the retry, and a user fork at the
// delegate's tail: the delegate and the user fork together have two
// rounds, fewer than LineTurns. numbered says whether the retry's context
// entry is a numbered node the delegate's fact names (the shape where
// context entries are messages) or a native entry with no number, so the
// fact names root's first user node instead.
func nativeGroupTree(t *testing.T, id nativeIDs, numbered bool) map[kernel.BranchID]Entry {
	t.Helper()
	s := newNativeSim(t)
	s.forkAt(id.root, "", wire.NodeRef{}, 0, OriginUser)
	first, firstNo := s.round(id.root, chat("root-model"))
	for range 3 {
		s.round(id.root, chat("root-model"))
	}
	s.forkAt(id.retry, id.root, first, firstNo, OriginUser)
	s.fold(PinSet{Branch: id.retry, Pinned: true})
	at, atNo := first, firstNo
	if numbered {
		at, atNo = s.node(id.retry, wire.RoleInjection, nil)
	} else {
		s.skip(id.retry)
	}
	s.node(id.retry, wire.RoleAssistant, chat("retry-model"))
	s.forkAt(id.delegate, id.retry, at, atNo, OriginDelegation)
	s.round(id.delegate, writer("delegate-model"))
	tail := wire.NodeRef{Branch: id.delegate, Seq: s.head[id.delegate]}
	s.forkAt(id.user, id.delegate, tail, s.no, OriginUser)
	s.round(id.user, chat("user-model"))
	s.want(id.root, id.retry, id.user)
	checkLineGraphIsATree(t, s.rows)
	return s.rows
}

// TestDelegateFromNativeEntryGroupsUserForkIntoMainLine pins a documented
// grouping change. Grouping merges entries by the message they share. When
// the retry's context entry was a numbered node, the delegate grew from it
// and the user fork inside the delegate shared that node with the pinned
// retry, so it listed in the retry's line. With a native context entry the
// delegate's fact names root's first user node, so the user fork is a
// sibling of the retry at that node, short and unpinned, and lists in the
// main line "0". Keeping the old grouping would need grouping to infer
// ownership from Parent rather than from the fork node; the change is
// accepted and disclosed instead, and this test holds it.
func TestDelegateFromNativeEntryGroupsUserForkIntoMainLine(t *testing.T) {
	for _, o := range nativeOrders {
		t.Run(o.name, func(t *testing.T) {
			id := o.ids

			rows := nativeGroupTree(t, id, true)
			if r, u := rows[id.retry], rows[id.user]; r.Group == "0" || u.Group != r.Group || !r.Primary || u.Primary {
				t.Errorf("numbered context entry: retry %q/%v, user fork %q/%v; want the user fork under the pinned retry's line",
					r.Group, r.Primary, u.Group, u.Primary)
			}

			rows = nativeGroupTree(t, id, false)
			r, u, root := rows[id.retry], rows[id.user], rows[id.root]
			if root.Group != "0" || !root.Primary {
				t.Errorf("root line %q/%v, want 0/primary", root.Group, root.Primary)
			}
			if r.Group == "0" || !r.Primary {
				t.Errorf("pinned retry line %q/%v, want its own line as its row", r.Group, r.Primary)
			}
			if u.Group != "0" || u.Primary {
				t.Errorf("user fork line %q/%v, want main line 0, not its row", u.Group, u.Primary)
			}
		})
	}
}
