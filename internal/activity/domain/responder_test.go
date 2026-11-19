package domain

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func chat(model string) *Responder { return &Responder{Mode: "chat", Model: model} }

func writer(model string) *Responder {
	return &Responder{Mode: ModeAgent, Model: model, Agent: "writer"}
}

// TestRespondersKeepTheLatestDistinct (row 8): one agent counts once
// whatever model it ran; a reply naming no responder is skipped.
func TestRespondersKeepTheLatestDistinct(t *testing.T) {
	s := newSim(t)
	s.fork("b", "", 0, 0)
	for _, r := range []*Responder{chat("m1"), writer("m2"), chat("m3"), chat("m4"), chat("m5"), writer("m6"), nil} {
		s.say("b", "assistant", "reply", r)
	}
	want := []Responder{*chat("m3"), *chat("m4"), *chat("m5"), *writer("m6")}
	if got := Responders(s.rows["b"]); !slices.Equal(got, want) {
		t.Fatalf("responders %+v, want %+v", got, want)
	}
}

// TestBranchRespondersFollowThePath (rows 8, 29): a branch sees its own
// replies and its ancestors' up to its fork point, never a sibling's; a
// hidden reply is no one's answer; an empty running branch names the path
// it continues.
func TestBranchRespondersFollowThePath(t *testing.T) {
	s := newSim(t)
	s.fork("main", "", 0, 0)
	s.say("main", "user", "u1", nil)
	s.say("main", "assistant", "a1", chat("model-a"))
	s.say("main", "user", "u2", nil)
	s.say("main", "assistant", "a2", chat("model-b"))
	s.fork("edit", "main", 2, 2)
	s.say("edit", "user", "u2'", nil)
	s.say("edit", "assistant", "a2'", writer("model-x"))
	s.fork("retry", "main", 3, 3)
	s.say("retry", "assistant", "a2''", chat("model-c"))
	s.say("retry", "user", "u3", nil)
	s.say("retry", "assistant", "a3", writer("model-y"))
	s.no++
	s.fold(MessageCommitted{Branch: "main", Head: 5, At: t0, Nodes: []wire.CommittedNode{
		{No: s.no, Role: "assistant", Preview: "summary", Responder: published(chat("model-z"))}}})
	hidden := s.no

	want := map[kernel.BranchID][]Responder{
		"main":  {*chat("model-a"), *chat("model-b")},
		"edit":  {*chat("model-a"), *writer("model-x")},
		"retry": {*chat("model-a"), *chat("model-c"), *writer("model-y")},
	}
	for b, w := range want {
		if got := Responders(s.rows[b]); !slices.Equal(got, w) {
			t.Errorf("%s responders %+v, want %+v", b, got, w)
		}
	}
	s.fork("running", "main", 5, hidden)
	s.fold(RunStarted{Branch: "running", Run: "r", At: t0})
	if got, w := Responders(s.rows["running"]), want["main"]; !slices.Equal(got, w) {
		t.Errorf("running responders %+v, want %+v", got, w)
	}
	// A grandchild inherits through its parent's inheritance.
	s.fork("deep", "retry", 1, 7)
	if got, w := Responders(s.rows["deep"]), []Responder{*chat("model-a"), *chat("model-c")}; !slices.Equal(got, w) {
		t.Errorf("deep responders %+v, want %+v", got, w)
	}
}

// Forking from a descendant at an earlier point on its ancestor path (a root
// edit at message 0, a retry of the first user turn before any reply, or an
// edit inside an ancestor prefix even after intermediate branches were
// deleted) keeps only the responders at or before that fork point.
func TestForkFromDescendantCutsInheritedRespondersAtForkPoint(t *testing.T) {
	s := newSim(t)
	s.fork("root", "", 0, 0)
	s.say("root", "user", "u1", nil)                  // no 1
	s.say("root", "assistant", "a1", chat("model-1")) // no 2
	s.say("root", "user", "u2", nil)                  // no 3
	s.say("root", "assistant", "a2", chat("model-2")) // no 4
	s.say("root", "assistant", "a3", chat("model-3")) // no 5
	s.say("root", "assistant", "a4", chat("model-4")) // no 6
	s.say("root", "assistant", "a5", chat("model-5")) // no 7
	s.fork("child", "root", 6, 7)
	s.say("child", "user", "u3", nil)                    // no 8
	s.say("child", "assistant", "a6", writer("model-6")) // no 9
	s.fork("grandchild", "child", 1, 8)
	s.say("grandchild", "assistant", "a7", chat("model-7")) // no 10

	// Even if ancestor branches are removed, grandchild retains exact message
	// numbers on its inherited responder marks.
	s.fold(BranchDeleted{Branch: "child"})
	s.fold(BranchDeleted{Branch: "root"})

	cases := []struct {
		name string
		at   wire.NodeRef
		atNo int64
		want []Responder
	}{
		{"root edit before first message", wire.NodeRef{Branch: "root", Seq: 1}, 0, nil},
		{"retry of first user message before first reply", wire.NodeRef{Branch: "root", Seq: 2}, 1, nil},
		{"fork at first reply recovers responder pushed out of top four", wire.NodeRef{Branch: "root", Seq: 3}, 2, []Responder{*chat("model-1")}},
		{"fork at user turn between replies", wire.NodeRef{Branch: "root", Seq: 4}, 3, []Responder{*chat("model-1")}},
		{"fork at second reply", wire.NodeRef{Branch: "root", Seq: 5}, 4, []Responder{*chat("model-1"), *chat("model-2")}},
		{"fork at child fork point", wire.NodeRef{Branch: "root", Seq: 7}, 7, []Responder{*chat("model-2"), *chat("model-3"), *chat("model-4"), *chat("model-5")}},
	}
	for _, tc := range cases {
		b := kernel.BranchID(tc.name)
		s.fold(BranchForked{Branch: b, Parent: "grandchild", Owner: "alice", Tree: "t",
			ForkAt: tc.at, AtNo: tc.atNo, Origin: OriginUser, At: t0})
		if got := Responders(s.rows[b]); !slices.Equal(got, tc.want) {
			t.Errorf("%s (atNo=%d): got %+v, want %+v", tc.name, tc.atNo, got, tc.want)
		}
	}
}

func TestResponderKey(t *testing.T) {
	for _, c := range []struct {
		r    Responder
		want string
	}{
		{Responder{Mode: ModeAgent, Agent: "w", Model: "m"}, "agent:w"},
		{Responder{Mode: ModeAgent, Model: "m"}, "agent-mode:m"},
		{Responder{Mode: "chat", Model: "m"}, "model:m"},
		// The old key was over the reply's model column: the served upstream.
		{Responder{Mode: "chat", Model: "m", Upstream: "up"}, "model:up"},
		{Responder{Mode: ModeAgent, Model: "m", Upstream: "up"}, "agent-mode:up"},
		{Responder{Mode: ModeAgent, Agent: "w", Model: "m", Upstream: "up"}, "agent:w"},
	} {
		if got := c.r.Key(); got != c.want {
			t.Errorf("%+v key %q, want %q", c.r, got, c.want)
		}
	}
}
