package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func prompts() []Prompt {
	return []Prompt{
		{Text: "pick", Options: []Option{{Label: "a"}, {Label: "b"}}},
		{Text: "many", Options: []Option{{Label: "x"}, {Label: "y"}, {Label: "z"}}, MultiSelect: true},
	}
}

func baseSpec(run kernel.RunID, call string) AskSpec {
	return AskSpec{Owner: "o1", Branch: "b1", RootBranch: "b1", Run: run, RootRun: "r1", ToolCallID: call,
		Policy: AwayPolicy{AwayTimeout: time.Minute}, Intent: AskIntent{Kind: KindQuestion, Prompts: prompts()}}
}

func approvalSpec() AskSpec {
	s := baseSpec("r1", "c1")
	s.Intent = AskIntent{Kind: KindApproval, Subject: &ApprovalSubject{Kind: MountMachine, Target: "m1"}}
	return s
}

func askQ(t testing.TB, run kernel.RunID, call string, edit func(*AskSpec)) Question {
	t.Helper()
	s := baseSpec(run, call)
	edit(&s)
	q, _, err := Ask(QuestionIDFor(s.Run, s.ToolCallID), s, NewPresence(PresenceKey{s.Owner, s.RootRun}), t0)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func TestAskRejects(t *testing.T) {
	tests := []struct {
		name string
		edit func(*AskSpec)
		err  error
	}{
		{"no owner", func(s *AskSpec) { s.Owner = "" }, ErrNoOwner},
		{"no tool call", func(s *AskSpec) { s.ToolCallID = "" }, ErrNoToolCall},
		{"no root run", func(s *AskSpec) { s.RootRun = "" }, ErrInvalidSpec},
		{"negative engaged timeout", func(s *AskSpec) { s.Policy.EngagedTimeout = -time.Second }, ErrInvalidSpec},
		{"no prompts", func(s *AskSpec) { s.Intent.Prompts = nil }, ErrInvalidPrompts},
		{"five prompts", func(s *AskSpec) { s.Intent.Prompts = append(append(prompts(), prompts()...), prompts()[0]) }, ErrInvalidPrompts},
		{"one option", func(s *AskSpec) { s.Intent.Prompts[0].Options = s.Intent.Prompts[0].Options[:1] }, ErrInvalidPrompts},
		{"repeated label", func(s *AskSpec) { s.Intent.Prompts[0].Options[1].Label = "a" }, ErrInvalidPrompts},
		{"question with subject", func(s *AskSpec) { s.Intent.Subject = &ApprovalSubject{Kind: MountMachine, Target: "m"} }, ErrInvalidSubject},
		{"approval no target", func(s *AskSpec) { *s = approvalSpec(); s.Intent.Subject.Target = "" }, ErrInvalidSubject},
		{"approval with prompts", func(s *AskSpec) { *s = approvalSpec(); s.Intent.Prompts = prompts() }, ErrInvalidPrompts},
		{"unknown kind", func(s *AskSpec) { s.Intent.Kind = "poll" }, ErrInvalidSpec},
	}
	for _, tt := range tests {
		s := baseSpec("r1", "c1")
		tt.edit(&s)
		_, _, err := Ask("q1", s, NewPresence(PresenceKey{s.Owner, s.RootRun}), t0)
		if !errors.Is(err, tt.err) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.err)
		}
	}
	s := baseSpec("r1", "c1")
	if _, _, err := Ask("q1", s, NewPresence(PresenceKey{"o2", "r1"}), t0); !errors.Is(err, ErrPresenceMismatch) {
		t.Errorf("foreign presence: %v", err)
	}
}

func TestAskDeadline(t *testing.T) {
	s := baseSpec("r1", "c1")
	key := PresenceKey{s.Owner, s.RootRun}
	tests := []struct {
		name string
		p    Presence
		want time.Time
	}{
		{"away", NewPresence(key), t0.Add(time.Minute)},
		{"expired lease", RestorePresence(key, []Lease{{Client: "c", Until: t0.Add(-time.Hour)}}), t0.Add(time.Minute)},
		{"watched", RestorePresence(key, []Lease{{Client: "c", Until: t0.Add(20 * time.Second)}}), t0.Add(80 * time.Second)},
	}
	for _, tt := range tests {
		q, ev, err := Ask("q1", s, tt.p, t0)
		if err != nil || !q.Deadline(tt.p).Equal(tt.want) || !ev.Deadline.Equal(tt.want) {
			t.Errorf("%s: deadline %s (%v), want %s", tt.name, q.Deadline(tt.p), err, tt.want)
		}
	}
}

func TestQuestionIDFor(t *testing.T) {
	a, b := QuestionIDFor("r1", "c1"), QuestionIDFor("r1", "c2")
	if a != QuestionIDFor("r1", "c1") || a == b || QuestionIDFor("r1c", "1") == QuestionIDFor("r1", "c1") {
		t.Fatal("QuestionIDFor not a function of its key")
	}
	if _, err := ParseQuestionID(string(a)); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseItemID(string(ItemIDFor("o", "k"))); err != nil {
		t.Fatal(err)
	}
}
