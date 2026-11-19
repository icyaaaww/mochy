package domain

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/msg/wire"
)

// Every entry carries the time its branch was created, which later facts
// do not move (old branches[].created_at, s10).
func TestEntryKeepsBranchCreationTime(t *testing.T) {
	s := newSim(t)
	s.fork("main", "", 0, 0)
	s.say("main", "user", "hi", nil)
	s.fold(RunStarted{Branch: "main", Run: "r1", At: t0.Add(time.Hour)})
	if got := s.rows["main"].CreatedAt; !got.Equal(t0) {
		t.Fatalf("CreatedAt = %v, want %v", got, t0)
	}
	at := t0.Add(time.Minute)
	s.fold(BranchForked{Branch: "fork", Owner: "alice", Tree: "t", Parent: "main",
		ForkAt: wire.NodeRef{Branch: "main", Seq: 1}, AtNo: 1, Origin: OriginUser, At: at.In(time.FixedZone("x", 3600))})
	if got := s.rows["fork"].CreatedAt; !got.Equal(at) || got.Location() != time.UTC {
		t.Fatalf("fork CreatedAt = %v, want %v in UTC", got, at)
	}
}

// A user fork shares its tree's title, as the old list named every branch
// after the tree (s11); a delegated branch keeps its task.
func TestForkInheritsTitle(t *testing.T) {
	s := newSim(t)
	s.fork("main", "", 0, 0)
	s.say("main", "user", "Draft the release notes", nil)
	s.fold(TitleSet{Branch: "main", Title: "Draft the relea..."})
	s.fork("kept", "main", 1, 1)
	if got := s.rows["kept"].Title; got != "Draft the relea..." {
		t.Fatalf("user fork title = %q, want the parent's", got)
	}
	s.fold(BranchForked{Branch: "agent", Owner: "alice", Tree: "t", Parent: "main", Origin: OriginDelegation,
		Spawn: &Spawn{Task: "check the build"}, At: t0})
	if got := s.rows["agent"].Title; got != "check the build" {
		t.Fatalf("delegated title = %q, want its task", got)
	}
}
