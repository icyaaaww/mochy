package domain

import (
	"errors"
	"testing"
	"time"
)

func sel(labels ...string) Selection { return Selection{Labels: labels} }

func TestValidateAnswer(t *testing.T) {
	q := askQ(t, "r1", "c1", func(*AskSpec) {})
	tests := []struct {
		name string
		a    Answer
		ok   bool
	}{
		{"valid", Answer{Selections: []Selection{sel("a"), sel("x", "y")}}, true},
		{"other", Answer{Selections: []Selection{sel("b"), {Other: "w"}}}, true},
		{"too few", Answer{Selections: []Selection{sel("a")}}, false},
		{"unknown label", Answer{Selections: []Selection{sel("q"), sel("x")}}, false},
		{"two on single", Answer{Selections: []Selection{sel("a", "b"), sel("x")}}, false},
		{"none chosen", Answer{Selections: []Selection{{}, sel("x")}}, false},
		{"other always offered", Answer{Selections: []Selection{{Other: "w"}, sel("x")}}, true},
		{"repeated label", Answer{Selections: []Selection{sel("a"), sel("x", "x")}}, false},
		{"verdict on question", Answer{Selections: []Selection{sel("a"), sel("x")}, Verdict: &Verdict{}}, false},
	}
	for _, tt := range tests {
		if err := ValidateAnswer(q, tt.a); (err == nil) != tt.ok || (err != nil && !errors.Is(err, ErrInvalidAnswer)) {
			t.Errorf("%s: err = %v", tt.name, err)
		}
	}
	ap := approval(t)
	for _, v := range []struct {
		v  *Verdict
		ok bool
	}{{ptr(Approve(ScopeOnce)), true}, {ptr(Deny()), true}, {ptr(Approve("")), false}, {&Verdict{Scope: ScopeOnce}, false}, {nil, false}} {
		if err := ValidateAnswer(ap, Answer{Verdict: v.v}); (err == nil) != v.ok {
			t.Errorf("verdict %+v: err = %v", v.v, err)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func approval(t *testing.T) Question {
	t.Helper()
	s := approvalSpec()
	q, ev, err := Ask("qa", s, NewPresence(PresenceKey{s.Owner, s.RootRun}), t0)
	if err != nil || ev.Subject != "m1" || ev.Kind != KindApproval {
		t.Fatalf("Ask approval = %+v, %v", ev, err)
	}
	return q
}

// An answer is checked and normalized against its question; the outcome it
// gives is a valid conclusion of that question and no other.
func TestAnswerOf(t *testing.T) {
	q := askQ(t, "r1", "c1", func(*AskSpec) {})
	o, err := AnswerOf(q, Answer{Selections: []Selection{sel("a"), {Labels: []string{"x"}, Other: "  w \n"}}})
	if err != nil || o.Kind != OutcomeAnswered || o.Answer.Selections[1].Other != "w" || DecisionOf(q.Kind(), o) != DecisionNone {
		t.Fatalf("AnswerOf = %+v %v", o, err)
	}
	if err := ValidOutcome(q, o); err != nil {
		t.Fatalf("own answer: %v", err)
	}
	if _, err := AnswerOf(q, Answer{Selections: []Selection{sel("a")}}); !errors.Is(err, ErrInvalidAnswer) {
		t.Errorf("short answer: %v", err)
	}
	for name, o := range map[string]Outcome{
		"answer not matching prompts": Answered(Answer{Selections: []Selection{sel("a")}}),
		"answered without answer":     {Kind: OutcomeAnswered},
		"unknown kind":                {Kind: "lost"},
		"pending":                     {},
		"timed out with an answer":    {Kind: OutcomeTimedOut, Answer: &Answer{}},
	} {
		if err := ValidOutcome(q, o); err == nil {
			t.Errorf("%s: valid", name)
		}
	}
}

func TestSettleDecisions(t *testing.T) {
	q := approval(t)
	tests := []struct {
		name  string
		o     Outcome
		dec   Decision
		state ApprovalState
	}{
		{"approve", Answered(Answer{Verdict: ptr(Approve(ScopeSession))}),
			DecisionApproved, ApprovalState{ApprovalApproved, ScopeSession}},
		{"deny", Answered(Answer{Verdict: ptr(Deny())}), DecisionDenied, ApprovalState{Status: ApprovalDenied}},
		{"time out", TimedOut(), DecisionTimedOut, ApprovalState{Status: ApprovalTimedOut}},
		{"supersede", Superseded("it1"), DecisionNone, ApprovalState{Status: ApprovalVoid}},
		{"abandon", Abandoned("run_ended"), DecisionNone, ApprovalState{Status: ApprovalVoid}},
	}
	if s := ApprovalStateOf(q, Outcome{}); s.Status != ApprovalPending {
		t.Fatalf("pending state = %+v", s)
	}
	for _, tt := range tests {
		if err := ValidOutcome(q, tt.o); err != nil {
			t.Errorf("%s: %v", tt.name, err)
		}
		if d := DecisionOf(q.Kind(), tt.o); d != tt.dec {
			t.Errorf("%s: decision %v, want %v", tt.name, d, tt.dec)
		}
		if s := ApprovalStateOf(q, tt.o); s != tt.state {
			t.Errorf("%s: state = %+v, want %+v", tt.name, s, tt.state)
		}
	}
	if s := ApprovalStateOf(askQ(t, "r1", "c1", func(*AskSpec) {}), Outcome{}); s != (ApprovalState{}) {
		t.Errorf("question state = %+v", s)
	}
}

// A due question times out at its deadline, not before.
func TestDue(t *testing.T) {
	q := askQ(t, "r1", "c1", func(s *AskSpec) { s.Policy = AwayPolicy{AwayTimeout: time.Minute} })
	p := NewPresence(q.PresenceKey())
	if q.Due(t0.Add(time.Minute-time.Nanosecond), p) || !q.Due(t0.Add(time.Minute), p) {
		t.Fatal("due before or not at the deadline")
	}
}
