package domain

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

type OutcomeKind string

const (
	OutcomeAnswered   OutcomeKind = "answered"
	OutcomeTimedOut   OutcomeKind = "timed_out"
	OutcomeSuperseded OutcomeKind = "superseded"
	OutcomeAbandoned  OutcomeKind = "abandoned"
)

// Outcome is how a Question settled, kept in its question execution's
// result slot; the zero Outcome means Pending. By is the
// superseding Item, zero when the cause was not a user turn.
type Outcome struct {
	Kind   OutcomeKind `json:"kind"`
	Answer *Answer     `json:"answer,omitempty"`
	By     ItemID      `json:"by,omitempty"`
	Reason string      `json:"reason,omitempty"`
}

func Answered(a Answer) Outcome    { return Outcome{Kind: OutcomeAnswered, Answer: &a} }
func TimedOut() Outcome            { return Outcome{Kind: OutcomeTimedOut} }
func Superseded(by ItemID) Outcome { return Outcome{Kind: OutcomeSuperseded, By: by} }
func Abandoned(reason string) Outcome {
	return Outcome{Kind: OutcomeAbandoned, Reason: reason}
}

func (o Outcome) Pending() bool { return o.Kind == "" }

func (o Outcome) Equal(p Outcome) bool {
	if o.Kind != p.Kind || o.By != p.By || o.Reason != p.Reason || (o.Answer == nil) != (p.Answer == nil) {
		return false
	}
	return o.Answer == nil || o.Answer.Equal(*p.Answer)
}

// ValidOutcome checks that o is a conclusion of q: a known kind, and an
// answer exactly when answered, fitting q.
func ValidOutcome(q Question, o Outcome) error {
	switch o.Kind {
	case OutcomeTimedOut, OutcomeSuperseded, OutcomeAbandoned:
		if o.Answer == nil {
			return nil
		}
	case OutcomeAnswered:
		if o.Answer != nil {
			return ValidateAnswer(q, *o.Answer)
		}
	}
	return fmt.Errorf("%w: %+v", ErrInvalidOutcome, o)
}

type Decision string

const (
	DecisionNone     Decision = ""
	DecisionApproved Decision = "approved"
	DecisionDenied   Decision = "denied"
	DecisionTimedOut Decision = "timed_out"
)

// DecisionOf is the only source of a Decision (D-inbox-27, D-inbox-31).
func DecisionOf(k QuestionKind, o Outcome) Decision {
	if k != KindApproval {
		return DecisionNone
	}
	switch {
	case o.Kind == OutcomeAnswered && o.Answer.Verdict != nil && o.Answer.Verdict.Approve:
		return DecisionApproved
	case o.Kind == OutcomeAnswered:
		return DecisionDenied
	case o.Kind == OutcomeTimedOut:
		return DecisionTimedOut
	}
	return DecisionNone
}

// normalized is a with each Other trimmed, the form it is checked and kept in.
func (a Answer) normalized() Answer {
	if len(a.Selections) == 0 {
		return a
	}
	out := a
	out.Selections = make([]Selection, len(a.Selections))
	for i, s := range a.Selections {
		out.Selections[i] = Selection{Labels: s.Labels, Other: strings.TrimSpace(s.Other)}
	}
	return out
}

// ValidateAnswer checks a against the Question's Kind and Prompts.
func ValidateAnswer(q Question, a Answer) error {
	if q.Kind() == KindApproval {
		if a.Verdict == nil || len(a.Selections) != 0 {
			return fmt.Errorf("%w: approval needs exactly a verdict", ErrInvalidAnswer)
		}
		// Approve needs a valid scope, Deny none.
		if a.Verdict.Approve != validScope(a.Verdict.Scope) {
			return fmt.Errorf("%w: verdict %+v", ErrInvalidAnswer, *a.Verdict)
		}
		return nil
	}
	if a.Verdict != nil || len(a.Selections) != len(q.spec.Intent.Prompts) {
		return fmt.Errorf("%w: need %d selections", ErrInvalidAnswer, len(q.spec.Intent.Prompts))
	}
	for i, s := range a.Selections {
		if err := validateSelection(q.spec.Intent.Prompts[i], s); err != nil {
			return fmt.Errorf("%w: prompt %d: %w", ErrInvalidAnswer, i, err)
		}
	}
	return nil
}

func validateSelection(p Prompt, s Selection) error {
	if n := utf8.RuneCountInString(s.Other); n > OtherLimit {
		return fmt.Errorf("other is %d characters, the limit is %d", n, OtherLimit)
	}
	for i, l := range s.Labels {
		known := slices.ContainsFunc(p.Options, func(o Option) bool { return o.Label == l })
		if !known || slices.Contains(s.Labels[:i], l) {
			return fmt.Errorf("label %q unknown or repeated", l)
		}
	}
	n := len(s.Labels)
	if s.Other != "" {
		n++
	}
	if n == 0 || (!p.MultiSelect && n != 1) {
		return fmt.Errorf("%d choices", n)
	}
	return nil
}
