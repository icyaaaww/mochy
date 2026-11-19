package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// AskIntent is what a tool encodes into tool.Deferred: Kind plus Prompts or
// Subject, no identity.
type AskIntent struct {
	Kind    QuestionKind     `json:"kind"`
	Prompts []Prompt         `json:"prompts,omitempty"`
	Subject *ApprovalSubject `json:"subject,omitempty"`
	// Approval is an approval's card, Shares the tool call whose pending
	// approval it shares (see Question.Shares); both only on an approval.
	Approval *ApprovalPrompt `json:"approval,omitempty"`
	Shares   string          `json:"shares,omitempty"`
}

// AskSpec is an AskIntent with the identity the run supplies. RootBranch
// equals Branch and RootRun equals Run when the root run asks (D-inbox-14).
type AskSpec struct {
	Owner      kernel.OwnerID
	Branch     kernel.BranchID
	RootBranch kernel.BranchID
	Run        kernel.RunID
	RootRun    kernel.RunID
	ToolCallID string
	// WireCall is the model's id of the call, the one the client sees in
	// the stream and addresses the question by; empty when unknown.
	WireCall string
	Policy   AwayPolicy
	Intent   AskIntent
}

// Question is a structured question or a mount approval: what
// was asked. Its conclusion is the result slot of the question execution
// run starts with it; the Outcome passed to the functions below
// is that slot, zero while it is pending. No deadline is stored: the away clock runs from AwayFrom or the end of the
// last presence lease, whichever is later, and a process that loads the
// question restarts it (RestartAwayClock), so a release gap is not counted
// as the user's time. Engaged is sticky: once the user started answering
// the window is the policy's engaged window.
type Question struct {
	id       QuestionID
	spec     AskSpec
	askedAt  time.Time
	awayFrom time.Time
	engaged  bool
}

// QuestionSnapshot is the persisted form of a Question.
type QuestionSnapshot struct {
	ID       QuestionID
	Spec     AskSpec
	AskedAt  time.Time
	AwayFrom time.Time
	Engaged  bool
}

type QuestionAsked struct {
	Question   QuestionID
	Owner      kernel.OwnerID
	Branch     kernel.BranchID
	RootBranch kernel.BranchID
	Run        kernel.RunID
	RootRun    kernel.RunID
	Kind       QuestionKind
	Subject    string
	// Deadline is when the question times out if nobody watches it from
	// the ask on; presence moves it.
	Deadline time.Time
}

// Ask opens a Question. p must be the presence of (s.Owner, s.RootRun).
func Ask(id QuestionID, s AskSpec, p Presence, now time.Time) (Question, QuestionAsked, error) {
	q := Question{id: id, spec: s, askedAt: now.UTC(), awayFrom: now.UTC()}
	if err := q.validate(); err != nil {
		return Question{}, QuestionAsked{}, err
	}
	if p.key != (PresenceKey{Owner: s.Owner, RootRun: s.RootRun}) {
		return Question{}, QuestionAsked{}, fmt.Errorf("%w: %+v", ErrPresenceMismatch, p.key)
	}
	e := q.Asked()
	e.Deadline = q.Deadline(p)
	return q, e, nil
}

// RestoreQuestion rebuilds a Question, rejecting shapes no command produces.
func RestoreQuestion(s QuestionSnapshot) (Question, error) {
	q := Question{id: s.ID, spec: s.Spec, askedAt: s.AskedAt.UTC(), awayFrom: s.AwayFrom.UTC(), engaged: s.Engaged}
	if err := q.validate(); err != nil {
		return Question{}, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
	}
	return q, nil
}

func (q Question) validate() error {
	s := q.spec
	switch {
	case s.Owner == "":
		return ErrNoOwner
	case s.ToolCallID == "":
		return ErrNoToolCall
	case q.id == "" || s.Branch == "" || s.RootBranch == "" || s.Run == "" || s.RootRun == "":
		return fmt.Errorf("%w: id, branches and runs are required", ErrInvalidSpec)
	case s.Policy.AwayTimeout < 0 || s.Policy.EngagedTimeout < 0:
		return fmt.Errorf("%w: negative away timeout", ErrInvalidSpec)
	}
	switch s.Intent.Kind {
	case KindQuestion:
		if s.Intent.Subject != nil || s.Intent.Approval != nil || s.Intent.Shares != "" {
			return fmt.Errorf("%w: question with subject", ErrInvalidSubject)
		}
		return validatePrompts(s.Intent.Prompts)
	case KindApproval:
		if len(s.Intent.Prompts) != 0 {
			return fmt.Errorf("%w: approval with prompts", ErrInvalidPrompts)
		}
		if err := validateApprovalPrompt(s.Intent.Approval); err != nil {
			return err
		}
		return validateSubject(s.Intent.Subject)
	}
	return fmt.Errorf("%w: kind %q", ErrInvalidSpec, s.Intent.Kind)
}
