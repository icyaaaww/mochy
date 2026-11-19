package domain

import "fmt"

// ApprovalPrompt is the card of a mount approval. The server writes it from
// stored rows, never from model input; Options[0] allows, Options[1]
// denies, and Default, the timeout's answer, is always the denial.
type ApprovalPrompt struct {
	Question string   `json:"question"`
	Detail   string   `json:"detail,omitempty"`
	Header   string   `json:"header"`
	Options  []Option `json:"options"`
	Default  string   `json:"default"`
}

// Verdict is the answer picking label: the first option allows, the second
// denies, any other label is no answer of this prompt.
func (p ApprovalPrompt) Verdict(label string) (Verdict, bool) {
	switch {
	case len(p.Options) != 2:
		return Verdict{}, false
	case label == p.Options[0].Label:
		return Approve(ScopeSession), true
	case label == p.Options[1].Label:
		return Deny(), true
	}
	return Verdict{}, false
}

// Label is the option verdict v picks, the inverse of Verdict; false for a
// prompt that is not two options.
func (p ApprovalPrompt) Label(v Verdict) (string, bool) {
	if len(p.Options) != 2 {
		return "", false
	}
	if v.Approve {
		return p.Options[0].Label, true
	}
	return p.Options[1].Label, true
}

func validateApprovalPrompt(p *ApprovalPrompt) error {
	switch {
	case p == nil:
		return nil
	case p.Question == "" || len(p.Options) != 2 || p.Options[0].Label == "" || p.Options[1].Label == "":
		return fmt.Errorf("%w: approval prompt needs a question and two options", ErrInvalidPrompts)
	case p.Default != p.Options[1].Label:
		return fmt.Errorf("%w: approval prompt defaults to %q, not its denial", ErrInvalidPrompts, p.Default)
	}
	return nil
}

// Shares is the tool call of the pending approval of the same run and
// subject that q waits on, empty when q asked itself. A sharing question has
// no card or execution of its own: its conclusion is the shared one's.
func (q Question) Shares() string { return q.spec.Intent.Shares }

// Concluder is the question whose execution holds q's conclusion.
func (q Question) Concluder() QuestionID {
	if s := q.Shares(); s != "" {
		return QuestionIDFor(q.Run(), s)
	}
	return q.id
}
