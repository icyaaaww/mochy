package domain

import (
	"fmt"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func kernelRun(i int) kernel.RunID { return kernel.RunID(fmt.Sprintf("r%d", i)) }

// TestBranchRunStateIsPerBranch (row 39): edit is running and not unread,
// retry ended unread, main never ran.
func TestBranchRunStateIsPerBranch(t *testing.T) {
	s := branchTree(t)
	s.fold(RunStarted{Branch: "retry", Run: "r-retry", ClientRun: "c-retry", At: t0})
	s.fold(RunEnded{Branch: "retry", Run: "r-retry", Outcome: OutcomeCompleted})
	s.fold(RunStarted{Branch: "edit", Run: "r-edit", ClientRun: "c-edit", At: t0})
	none := NewReadReceipt("alice", "x")

	edit := NewListItem(s.rows["edit"], none)
	if edit.ActiveRun == nil || *edit.ActiveRun != (RunView{Run: "r-edit", ClientRun: "c-edit", Status: RunRunning}) ||
		edit.Unread || Status(edit.Entry) != StatusRunning {
		t.Errorf("edit %+v", edit)
	}
	retry := NewListItem(s.rows["retry"], none)
	if !retry.Unread || retry.ActiveRun != nil || len(retry.UnreadRuns) != 1 ||
		*retry.LatestRun != (RunView{Run: "r-retry", ClientRun: "c-retry", Status: RunSucceeded, FinalNo: PathEnd(retry.Entry)}) {
		t.Errorf("retry %+v", retry)
	}
	main := NewListItem(s.rows["main"], none)
	if main.LatestRun != nil || main.UnreadRuns == nil || len(main.UnreadRuns) != 0 || main.Unread {
		t.Errorf("main %+v", main)
	}
}

// TestRunFinalIsItsOwn: an ended run keeps the branch's last message at
// its end (old final_message_id), so an older unread run names its own
// last message after later runs wrote more; a restored run names the one
// recorded for it.
func TestRunFinalIsItsOwn(t *testing.T) {
	s := branchTree(t)
	s.fold(RunStarted{Branch: "retry", Run: "r1", At: t0})
	s.fold(RunEnded{Branch: "retry", Run: "r1", Outcome: OutcomeCompleted})
	first := PathEnd(s.rows["retry"])
	s.fold(MessageCommitted{Branch: "retry", Head: 2, Nodes: []wire.CommittedNode{{No: first + 5, Role: "assistant", Visible: true}}, At: t0})
	s.fold(RunStarted{Branch: "retry", Run: "r2", At: t0})
	s.fold(RunEnded{Branch: "retry", Run: "r2", Outcome: OutcomeCompleted})
	s.fold(RunStarted{Branch: "retry", Run: "r3", At: t0})
	s.fold(RunEnded{Branch: "retry", Run: "r3", Outcome: OutcomeFailed, FinalNo: 4})
	got := NewListItem(s.rows["retry"], NewReadReceipt("alice", "retry")).UnreadRuns
	want := []int64{first, first + 5, 4}
	for i, r := range got {
		if r.FinalNo != want[i] {
			t.Errorf("run %s final %d, want %d", r.Run, r.FinalNo, want[i])
		}
	}
	if len(got) != 3 {
		t.Fatalf("unread runs %+v", got)
	}
}

// TestRunFinalSkipsToolResults: a run that ends on a tool error result
// names the assistant text before it, as the old final_message_id did
// (max id over the session's visible user and assistant messages); a
// branch with no visible message of its own names 0.
func TestRunFinalSkipsToolResults(t *testing.T) {
	s := branchTree(t)
	s.fold(RunStarted{Branch: "retry", Run: "r1", At: t0})
	text := s.say("retry", "assistant", "let me check", nil)
	s.no++
	s.fold(MessageCommitted{Branch: "retry", Head: s.rows["retry"].HeadSeq + 1, At: t0,
		Nodes: []wire.CommittedNode{{No: s.no, Role: "tool", Preview: "error: no such file"}}})
	s.fold(RunEnded{Branch: "retry", Run: "r1", Outcome: OutcomeFailed})
	if got := LatestRun(s.rows["retry"]).FinalNo; got != text {
		t.Errorf("final %d, want the assistant text %d (path end %d)", got, text, PathEnd(s.rows["retry"]))
	}

	s.fork("quiet", "main", 4, 4)
	s.fold(RunStarted{Branch: "quiet", Run: "r2", At: t0})
	s.no++
	s.fold(MessageCommitted{Branch: "quiet", Head: 1, At: t0, Nodes: []wire.CommittedNode{{No: s.no, Role: "injection"}}})
	s.fold(RunEnded{Branch: "quiet", Run: "r2", Outcome: OutcomeFailed})
	if got := LatestRun(s.rows["quiet"]).FinalNo; got != 0 {
		t.Errorf("final of a branch with no visible message %d, want 0", got)
	}
}

// Every outcome maps to the status the list shows; a run that ends without
// writing still counts as one more ended run.
func TestRunOutcomes(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	outcomes := []RunOutcome{OutcomeCompleted, OutcomeFailed, OutcomeCancelled, OutcomeInterrupted}
	for i, o := range outcomes {
		run := RunStarted{Branch: "b", Run: kernelRun(i), At: t0}
		s.fold(run)
		if cs := s.fold(RunStarted{Branch: "b", Run: run.Run}); cs != nil {
			t.Fatal("a repeated RunStarted changed the entry")
		}
		s.fold(RunEnded{Branch: "b", Run: run.Run, Outcome: o})
		if cs := s.fold(RunEnded{Branch: "b", Run: run.Run, Outcome: o}); cs != nil {
			t.Fatal("a repeated RunEnded changed the entry")
		}
	}
	e := s.rows["b"]
	var got []RunStatus
	for _, r := range e.Runs {
		got = append(got, r.Status)
	}
	if want := []RunStatus{RunSucceeded, RunFailed, RunCancelled, RunInterrupted}; !slices.Equal(got, want) || e.LastEndedSeq != 4 {
		t.Fatalf("statuses %v ended %d", got, e.LastEndedSeq)
	}
	// 钉待定行为：F:conversation#5 — naming a run acknowledges every earlier
	// ended run too (AckUpTo is the high-water mark); the semantics are
	// undecided, so only today's behavior is pinned.
	if up := AckUpTo(e, []kernel.RunID{kernelRun(1), "unknown"}); up != 2 {
		t.Fatalf("AckUpTo = %d, want 2", up)
	}
}

// 钉待定行为：F:conversation#4 — a branch remembers its last 16 runs today and
// unread stays exact past that; the checklist marks the bound as undecided.
func TestRunRecordsAreBounded(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	for i := range MaxRunRecords + 3 {
		s.fold(RunStarted{Branch: "b", Run: kernelRun(i), At: t0})
		s.fold(RunEnded{Branch: "b", Run: kernelRun(i), Outcome: OutcomeCompleted})
	}
	e := s.rows["b"]
	if len(e.Runs) != MaxRunRecords || e.Runs[0].Run != kernelRun(3) || !Unread(e, NewReadReceipt("o", "b")) {
		t.Fatalf("runs %d first %s", len(e.Runs), e.Runs[0].Run)
	}
}

// Questions count only for the active root run and go with it (D-act-28).
func TestQuestions(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	if cs := s.fold(QuestionAsked{Question: "q0", RootRun: "r1", RootBranch: "b"}); cs != nil {
		t.Fatal("a question without a run changed the entry")
	}
	s.fold(RunStarted{Branch: "b", Run: "r1", At: t0})
	s.fold(QuestionAsked{Question: "q1", RootRun: "r1", RootBranch: "b"})
	if cs := s.fold(QuestionAsked{Question: "q2", RootRun: "other", RootBranch: "b"}); cs != nil {
		t.Fatal("another run's question changed the entry")
	}
	if Status(s.rows["b"]) != StatusAwaitingInput {
		t.Fatalf("status %s", Status(s.rows["b"]))
	}
	s.fold(QuestionSettled{Question: "q1", RootBranch: "b"})
	if Status(s.rows["b"]) != StatusRunning {
		t.Fatalf("status %s", Status(s.rows["b"]))
	}
	s.fold(QuestionAsked{Question: "q3", RootRun: "r1", RootBranch: "b"})
	s.fold(RunEnded{Branch: "b", Run: "r1", Outcome: OutcomeCompleted})
	if e := s.rows["b"]; len(e.PendingQuestions) != 0 || Status(e) != StatusIdle {
		t.Fatalf("after end %+v", e)
	}
}

// Facts on a branch with no row change nothing (D-act-12); TreeDeleted
// removes every row; a title and a pin are kept.
func TestFoldMissingAndMetadata(t *testing.T) {
	s := branchTree(t)
	for _, f := range []Fact{MessageCommitted{Branch: "gone", Head: 1, Nodes: []wire.CommittedNode{{No: 1}}},
		RunStarted{Branch: "gone", Run: "r"}, BranchDeleted{Branch: "gone"}, TitleSet{Branch: "main"}} {
		if cs := s.fold(f); cs != nil {
			t.Errorf("%T changed %+v", f, cs)
		}
	}
	s.fold(TitleSet{Branch: "main", Title: "T"})
	s.fold(PinSet{Branch: "main", Pinned: true})
	if e := s.rows["main"]; e.Title != "T" || !e.Pinned {
		t.Fatalf("main %+v", e)
	}
	spawn := &Spawn{ParentTree: "t", ParentBranch: "main", Task: "Explore auth", AgentID: "a"}
	s.fold(BranchForked{Branch: "sub", Owner: "alice", Tree: "t", Parent: "main", Origin: OriginDelegation, Spawn: spawn})
	if e := s.rows["sub"]; e.Title != "Explore auth" || e.Spawn != spawn {
		t.Fatalf("spawned %+v", e)
	}
	if cs := s.fold(TreeDeleted{Tree: "t", Owner: "alice"}); len(cs) != 4 || len(s.rows) != 0 {
		t.Fatalf("tree delete %d changes, %d rows left", len(cs), len(s.rows))
	}
}

// The old conversation_runs.stop: a failed run's record keeps how it
// stopped on its channels, which the latest, active-no-more and unread
// views show; an end that is not a failure keeps none.
func TestRunEndedKeepsItsStop(t *testing.T) {
	stop := &wire.RunStop{Kind: "channel_failed", Channel: "c", ProviderID: "p", Error: "e", At: t0}
	for _, tc := range []struct {
		o    RunOutcome
		want *wire.RunStop
	}{{OutcomeFailed, stop}, {OutcomeCancelled, nil}, {OutcomeCompleted, nil}} {
		s := newSim(t)
		s.fork("main", "", 0, 0)
		s.fold(RunStarted{Branch: "main", Run: "r1", At: t0})
		s.fold(RunEnded{Branch: "main", Run: "r1", Outcome: tc.o, Stop: stop})
		e := s.rows["main"]
		if got := LatestRun(e).Stop; got != tc.want {
			t.Errorf("%s: latest stop %+v, want %+v", tc.o, got, tc.want)
		}
		if us := UnreadRuns(e, ReadReceipt{}); len(us) != 1 || us[0].Stop != tc.want {
			t.Errorf("%s: unread %+v", tc.o, us)
		}
	}
}
