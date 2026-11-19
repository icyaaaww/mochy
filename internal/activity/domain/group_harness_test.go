package domain

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// msgTree builds a message tree the way the old grouping tests did:
// numbered in commit order, each message with a parent, turns titled q<No>.
type msgTree struct {
	parent map[int64]int64
	turn   map[int64]bool
	role   map[int64]string
	next   int64
}

func newMsgTree() *msgTree {
	return &msgTree{parent: map[int64]int64{}, turn: map[int64]bool{}, role: map[int64]string{}, next: 1}
}

// chat appends turns user/assistant pairs after parent and returns the
// last number.
func (t *msgTree) chat(parent int64, turns int) int64 {
	for range turns {
		parent = t.add(parent, "user", true)
		parent = t.add(parent, "assistant", false)
	}
	return parent
}

// reply appends one assistant message.
func (t *msgTree) reply(parent int64) int64 { return t.add(parent, "assistant", false) }

// notice appends a user-role message that is not a turn: a hidden reminder
// or a task notification.
func (t *msgTree) notice(parent int64) int64 { return t.add(parent, "user", false) }

func (t *msgTree) add(parent int64, role string, turn bool) int64 {
	no := t.next
	t.next++
	t.parent[no], t.role[no], t.turn[no] = parent, role, turn
	return no
}

// entry is one list entry: the last message of its path and its state.
type entry struct {
	end     int64
	minutes int // last activity, minutes after a fixed base
	pinned  bool
	agent   bool
}

// line is what grouping gives an entry; title is the one the list shows.
type line struct {
	group   string
	primary bool
	title   string
}

var groupBase = time.Date(2026, 10, 14, 9, 0, 0, 0, time.UTC)

// group lays the tree out as one branch per entry, s0, s1, ...: an entry
// owns the messages of its path no earlier entry owns and forks where they
// start. It folds the facts that build those branches, keeps every entry
// listed (an entry other branches grow from is still being written), and
// returns each entry's line. A run on every entry keeps it listed;
// grouping does not read runs.
func (t *msgTree) group(tb *testing.T, entries ...entry) []line {
	tb.Helper()
	rows, branches := t.build(tb, entries...)
	out := make([]line, len(entries))
	for i, b := range branches {
		e := rows[b]
		out[i] = line{group: e.Group, primary: e.Primary, title: DisplayTitle(e)}
	}
	return out
}

// build folds the tree's facts and returns every row and the entries'
// branches.
func (t *msgTree) build(tb *testing.T, entries ...entry) (map[kernel.BranchID]Entry, []kernel.BranchID) {
	tb.Helper()
	s := newSim(tb)
	owner := map[int64]kernel.BranchID{}
	pos := map[int64]kernel.Seq{}
	var commits []int64
	branches := make([]kernel.BranchID, len(entries))
	for i, e := range entries {
		b := kernel.BranchID(fmt.Sprintf("s%d", i))
		branches[i] = b
		var own []int64
		at := e.end
		for ; at != 0 && owner[at] == ""; at = t.parent[at] {
			own = append(own, at)
		}
		slices.Reverse(own)
		f := BranchForked{Branch: b, Owner: "alice", Tree: "t", Origin: OriginUser, AtNo: at,
			At: groupBase.Add(time.Duration(e.minutes) * time.Minute)}
		if at != 0 {
			f.Parent, f.ForkAt = owner[at], wire.NodeRef{Branch: owner[at], Seq: pos[at]}
		}
		if e.agent {
			f.Origin = OriginDelegation
		}
		s.fold(f)
		s.fold(TitleSet{Branch: b, Title: "tree"})
		if e.pinned {
			s.fold(PinSet{Branch: b, Pinned: true})
		}
		for j, no := range own {
			owner[no], pos[no] = b, kernel.Seq(j+1)
		}
		commits = append(commits, own...)
	}
	slices.Sort(commits)
	for _, no := range commits {
		n := wire.CommittedNode{No: no, Role: wire.Role(t.role[no]), Visible: t.turn[no] || t.role[no] == "assistant", Turn: t.turn[no]}
		if n.Turn {
			n.Preview = fmt.Sprintf("q%d", no)
		}
		s.fold(MessageCommitted{Branch: owner[no], Head: pos[no], At: groupBase.Add(-time.Hour), Nodes: []wire.CommittedNode{n}})
	}
	for _, b := range branches {
		s.fold(RunStarted{Branch: b, Run: kernel.RunID("r-" + b)})
	}
	for i, b := range branches {
		if !s.rows[b].Listed {
			tb.Fatalf("entry %d (%s) is not listed: %+v", i, b, s.rows[b])
		}
	}
	return s.rows, branches
}

func checkLines(t *testing.T, got []line, want ...line) {
	t.Helper()
	for i, w := range want {
		if got[i] != w {
			t.Errorf("entry %d: got %+v, want %+v", i, got[i], w)
		}
	}
}

// q is the key and title of a line started at turn no.
func q(no int64, primary bool) line {
	return line{group: fmt.Sprint(no), primary: primary, title: fmt.Sprintf("q%d", no)}
}

func tree0(primary bool) line { return line{group: "0", primary: primary, title: "tree"} }
