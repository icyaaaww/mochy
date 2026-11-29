package domain

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

var t0 = time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)

// sim folds facts the way ProjectFacts does, keeping every row.
type sim struct {
	t    *testing.T
	rows map[kernel.BranchID]Entry
	no   int64
}

func newSim(t *testing.T) *sim { return &sim{t: t, rows: map[kernel.BranchID]Entry{}} }

func (s *sim) fold(f Fact) []Change {
	s.t.Helper()
	var tree []Entry
	for _, e := range s.rows {
		tree = append(tree, e)
	}
	cs := Fold(tree, f)
	for _, c := range cs {
		if c.Removed {
			delete(s.rows, c.Entry.Branch)
		} else {
			s.rows[c.Entry.Branch] = c.Entry
		}
	}
	return cs
}

func (s *sim) fork(b, parent kernel.BranchID, at kernel.Seq, atNo int64) {
	f := BranchForked{Branch: b, Owner: "alice", Tree: "t", Parent: parent, AtNo: atNo, Origin: OriginUser, At: t0}
	if parent != "" {
		f.ForkAt = wire.NodeRef{Branch: parent, Seq: at}
	}
	s.fold(f)
}

// say appends one node and returns its message number.
func (s *sim) say(b kernel.BranchID, role, text string, who *Responder) int64 {
	s.no++
	head := s.rows[b].HeadSeq + 1
	s.fold(MessageCommitted{Branch: b, Head: head, At: t0.Add(time.Duration(s.no) * time.Second),
		Nodes: []wire.CommittedNode{{No: s.no, Role: wire.Role(role), Visible: true, Preview: text, Responder: published(who)}}})
	return s.no
}

// published is r as conversation publishes it on a committed node.
func published(r *Responder) *wire.Responder {
	if r == nil {
		return nil
	}
	return &wire.Responder{Agent: r.Agent, Mode: r.Mode, Model: r.Model, Upstream: r.Upstream}
}

func (s *sim) listed() []kernel.BranchID {
	var out []kernel.BranchID
	for _, b := range slices.Sorted(maps.Keys(s.rows)) {
		if s.rows[b].Listed {
			out = append(out, b)
		}
	}
	return out
}

func (s *sim) want(bs ...kernel.BranchID) {
	s.t.Helper()
	slices.Sort(bs)
	if got := s.listed(); !slices.Equal(got, bs) {
		s.t.Fatalf("listed = %v, want %v", got, bs)
	}
}

// branchTree is the old test fixture:
//
//	main:  u1 ── a1 ── u2 ── a2
//	edit:         └─ u2' ── a2'      (from a1)
//	retry:               └─ a2''     (from u2)
func branchTree(t *testing.T) *sim {
	s := newSim(t)
	s.fork("main", "", 0, 0)
	s.say("main", "user", "u1", nil)
	s.say("main", "assistant", "a1", nil)
	s.say("main", "user", "u2", nil)
	s.say("main", "assistant", "a2", nil)
	s.fork("edit", "main", 2, 2)
	s.say("edit", "user", "u2'", nil)
	s.say("edit", "assistant", "a2'", nil)
	s.fork("retry", "main", 3, 3)
	s.say("retry", "assistant", "a2''", nil)
	return s
}

// TestBranchEntriesAreLeaves: every leaf is an entry with its own tail as
// preview (old TestBranchEntriesAreLeaves, row 3).
func TestBranchEntriesAreLeaves(t *testing.T) {
	s := branchTree(t)
	s.want("main", "edit", "retry")
	for b, want := range map[kernel.BranchID]string{"main": "a2", "edit": "a2'", "retry": "a2''"} {
		if got := s.rows[b].Preview.Text; got != want {
			t.Errorf("%s preview %q, want %q", b, got, want)
		}
	}
	s.fork("grown", "main", 4, 4)
	s.want("main", "edit", "retry")
	s.say("grown", "user", "u3", nil)
	s.want("grown", "edit", "retry")
}

// TestBranchEntriesAroundTails (rows 4, 5): an idle empty retry neither
// shows nor hides its parent, a running one does both; a branch a run still
// writes stays listed once another grows from its tail; deleting or ending
// the branch that hid a parent brings the parent back.
func TestBranchEntriesAroundTails(t *testing.T) {
	s := branchTree(t)
	s.fork("grown", "main", 4, 4)
	s.say("grown", "user", "u3", nil)
	s.want("grown", "edit", "retry")
	s.fork("idle", "retry", 1, 7)
	s.want("grown", "edit", "retry")
	s.fold(RunStarted{Branch: "idle", Run: "r-idle", At: t0})
	s.want("grown", "edit", "idle")
	s.fold(RunStarted{Branch: "edit", Run: "r-edit", At: t0})
	s.fork("fork", "edit", 2, 6)
	s.say("fork", "user", "fork", nil)
	s.want("grown", "edit", "idle", "fork")

	s.fold(RunEnded{Branch: "idle", Run: "r-idle", Outcome: OutcomeFailed})
	s.want("grown", "edit", "retry", "fork")
	s.fold(RunEnded{Branch: "edit", Run: "r-edit", Outcome: OutcomeCompleted})
	s.want("grown", "retry", "fork")
	cs := s.fold(BranchDeleted{Branch: "grown"})
	s.want("main", "retry", "fork")
	if len(cs) != 2 || !cs[0].Removed || cs[0].Entry.Branch != "grown" || cs[1].Entry.Branch != "main" || !cs[1].Entry.Listed {
		t.Fatalf("delete changes = %+v, want grown removed and main listed", cs)
	}
}

// A pending user_message inbox item keeps an otherwise hidden branch listed
// (code:conversation#12 b).
func TestPendingInputKeepsEntry(t *testing.T) {
	s := branchTree(t)
	s.fork("queued", "main", 4, 4)
	s.want("main", "edit", "retry")
	s.fold(InboxPending{Branch: "queued", Item: "i1"})
	s.want("main", "edit", "retry", "queued")
	if cs := s.fold(InboxPending{Branch: "queued", Item: "i1"}); cs != nil {
		t.Fatalf("repeated pending item changed %+v", cs)
	}
	s.fold(InboxSettled{Branch: "queued", Item: "i1"})
	s.want("main", "edit", "retry")
}

// TestBranchEntriesReportPathEnd (row 7): its own last message, else the
// one it grows from, else 0.
func TestBranchEntriesReportPathEnd(t *testing.T) {
	s := branchTree(t)
	s.fork("pending", "main", 3, 3)
	s.fold(RunStarted{Branch: "pending", Run: "r", At: t0})
	s.fork("bare", "", 0, 0)
	want := map[kernel.BranchID]int64{"main": 4, "edit": 6, "retry": 7, "pending": 3, "bare": 0}
	for b, end := range want {
		if got := PathEnd(s.rows[b]); got != end {
			t.Errorf("path end of %s = %d, want %d", b, got, end)
		}
	}
}

// A context injection is hidden context that history leaves out, so it
// never ends the path: between the run's epoch and its reply the path ends
// at the question, a run that fails before replying leaves it there, a
// tool result still ends it, and a branch whose own nodes are all
// injections ends where it grows from, as an empty one does.
func TestHiddenInjectionIsNoPathEnd(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	s.fold(MessageCommitted{Branch: "b", Head: 2, At: t0, Nodes: []wire.CommittedNode{
		{No: 1, Role: wire.RoleUser, Visible: true, Preview: "question"},
		{No: 2, Role: wire.RoleInjection},
	}})
	if got := PathEnd(s.rows["b"]); got != 1 {
		t.Fatalf("path end before the reply = %d, want the question 1", got)
	}
	s.fold(MessageCommitted{Branch: "b", Head: 4, At: t0, Nodes: []wire.CommittedNode{
		{No: 3, Role: wire.RoleAssistant, Visible: true, Preview: "answer"},
		{No: 4, Role: wire.RoleTool},
	}})
	if got := PathEnd(s.rows["b"]); got != 4 {
		t.Fatalf("path end after a tool round = %d, want the result 4", got)
	}
	s.fork("re", "b", 1, 1)
	s.fold(MessageCommitted{Branch: "re", Head: 1, At: t0, Nodes: []wire.CommittedNode{{No: 5, Role: wire.RoleInjection}}})
	if got := PathEnd(s.rows["re"]); got != 1 {
		t.Fatalf("path end of a branch with only injections = %d, want its fork point 1", got)
	}
	empty := maps.Clone(s.rows)
	e := empty["re"]
	e.HeadSeq, e.OwnNodes, e.MaxNo, e.Spans = 0, 0, 0, nil
	empty["re"] = e
	if got, want := lineMarks(s.rows)["re"], lineMarks(empty)["re"]; got != want || got.group == "" {
		t.Fatalf("line of a branch with only injections %+v, want an empty one's %+v", got, want)
	}
}

// Row 6: tool results, tool-call-only rounds and hidden nodes do not move
// the preview; it is cut to 200 runes on a rune boundary.
func TestPreviewSkipsWhatSaysNothing(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	s.fold(MessageCommitted{Branch: "b", Head: 4, At: t0, Nodes: []wire.CommittedNode{
		{No: 1, Role: "user", Visible: true, Preview: "question"},
		{No: 2, Role: "assistant", Visible: true, Preview: "answer"},
		{No: 3, Role: "assistant", Visible: true},
		{No: 4, Role: "tool", Preview: `{"error":"context canceled"}`},
	}})
	if p := s.rows["b"].Preview; p != (Preview{Role: "assistant", Text: "answer"}) {
		t.Fatalf("preview %+v", p)
	}
	long := strings.Repeat("回复", 200)
	s.fold(MessageCommitted{Branch: "b", Head: 5, At: t0, Nodes: []wire.CommittedNode{{No: 5, Role: "assistant", Visible: true, Preview: long}}})
	if got := s.rows["b"].Preview.Text; got != string([]rune(long)[:200]) {
		t.Fatalf("preview has %d runes", len([]rune(got)))
	}
	exact := strings.Repeat("字", 200)
	if got := NewPreview("user", exact).Text; got != exact {
		t.Fatal("a 200-rune text was cut")
	}
}
