package domain

import (
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// claim folds what the run's claim commits: the item settled, the user
// turn appended and, on a new tree, its auto title.
func (s *sim) claim(br kernel.BranchID, run kernel.RunID, item InputID, text, title string) {
	s.t.Helper()
	s.fold(InboxSettled{Branch: br, Item: item, Run: run})
	s.no++
	s.fold(MessageCommitted{Branch: br, Head: s.rows[br].HeadSeq + 1, At: t0.Add(time.Duration(s.no) * time.Second),
		Nodes: []wire.CommittedNode{{No: s.no, Role: "user", Visible: true, Preview: text, Turn: true}}})
	if title != "" {
		s.fold(TitleSet{Branch: br, Title: title})
	}
}

// The old server started a run and appended its user message in one
// transaction, so the list never showed the run without its message: a
// new conversation first appears with its message and auto title, and a
// second turn shows running together with its preview (s10). The server admits
// the run, then appends the message when the run claims it.
func TestAdmittedRunShowsWithItsTurn(t *testing.T) {
	t.Run("new conversation", func(t *testing.T) {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		s.fold(InboxPending{Branch: "main", Item: "i1"})
		s.fold(RunStarted{Branch: "main", Run: "r1", ClientRun: "c1", At: t0})
		s.want()
		s.claim("main", "r1", "i1", "Summarize the quarterly report", "Summarize the q...")
		s.want("main")
		e := s.rows["main"]
		if Status(e) != StatusRunning || e.Title != "Summarize the q..." || e.Preview.Text != "Summarize the quarterly report" {
			t.Fatalf("entry %+v", e)
		}
		if r := ActiveRun(e); r == nil || r.ClientRun != "c1" {
			t.Fatalf("active run %+v", r)
		}
	})
	t.Run("second turn", func(t *testing.T) {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		s.say("main", "user", "u1", nil)
		s.say("main", "assistant", "first answer", nil)
		s.fold(InboxPending{Branch: "main", Item: "i2"})
		s.fold(RunStarted{Branch: "main", Run: "r2", At: t0})
		if e := s.rows["main"]; !e.Listed || Status(e) != StatusIdle || e.Preview.Text != "first answer" {
			t.Fatalf("before the claim %+v", e)
		}
		s.claim("main", "r2", "i2", "and the costs", "")
		if e := s.rows["main"]; Status(e) != StatusRunning || e.Preview.Text != "and the costs" {
			t.Fatalf("after the claim %+v", e)
		}
	})
	t.Run("more queued than one claim takes", func(t *testing.T) {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		for i := range 9 {
			s.fold(InboxPending{Branch: "main", Item: InputID(fmt.Sprintf("i%d", i))})
		}
		s.fold(RunStarted{Branch: "main", Run: "r1", At: t0})
		for i := range 8 {
			s.claim("main", "r1", InputID(fmt.Sprintf("i%d", i)), "turn", "")
		}
		e := s.rows["main"]
		if Status(e) != StatusRunning || len(e.PendingInputs) != 1 {
			t.Fatalf("after a claim of 8 of 9: status %s, pending %v", Status(e), e.PendingInputs)
		}
	})
	t.Run("withdrawn input does not start it", func(t *testing.T) {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		s.fold(InboxPending{Branch: "main", Item: "i1"})
		s.fold(InboxPending{Branch: "main", Item: "i2"})
		s.fold(RunStarted{Branch: "main", Run: "r1", At: t0})
		s.fold(InboxSettled{Branch: "main", Item: "i2"})
		if e := s.rows["main"]; e.ActiveRunID != "" {
			t.Fatalf("a withdrawal began the held run: %+v", e)
		}
		s.claim("main", "r1", "i1", "turn", "")
		if e := s.rows["main"]; Status(e) != StatusRunning {
			t.Fatalf("after the claim %+v", e)
		}
	})
	t.Run("ends before the claim", func(t *testing.T) {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		s.fold(InboxPending{Branch: "main", Item: "i1"})
		s.fold(RunStarted{Branch: "main", Run: "r1", At: t0})
		s.fold(RunEnded{Branch: "main", Run: "r1", Outcome: OutcomeFailed})
		s.want("main")
		e := s.rows["main"]
		if Status(e) != StatusIdle || LatestRun(e) == nil || LatestRun(e).Status != RunFailed {
			t.Fatalf("entry %+v", e)
		}
	})
}
