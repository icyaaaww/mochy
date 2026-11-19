package domain

import "github.com/mochyai/mochy/internal/kernel"

// Supersedes reports whether a new Turn i replaces questions: only a
// SendNow Turn does; a plain send waits behind the question (D-inbox-13,
// reversed to the old rule).
func Supersedes(i Item) bool { return Superseding(i.kind, i.mode) }

// Superseding is Supersedes for an item of kind k and mode m not yet
// written.
func Superseding(k ItemKind, m Mode) bool { return k == Turn && m == SendNow }

// SupersededBy returns the indexes of the pending questions a new SendNow
// Turn i replaces: same Owner, and Branch or RootBranch equal to i's
// branch, so a turn on the root branch replaces a sub-agent's question
// (D-inbox-14).
func SupersededBy(i Item, pending []Question) []int {
	if !Supersedes(i) {
		return nil
	}
	var idx []int
	for n, q := range pending {
		if q.Owner() == i.owner && (q.Branch() == i.branch || q.RootBranch() == i.branch) {
			idx = append(idx, n)
		}
	}
	return idx
}

// ApprovalRef ties an approval to the facts environment applies.
type ApprovalRef struct {
	Question   QuestionID
	Run        kernel.RunID
	ToolCallID string
}

type ApprovalStatus string

const (
	ApprovalNone     ApprovalStatus = ""
	ApprovalPending  ApprovalStatus = "pending"
	ApprovalApproved ApprovalStatus = "approved"
	ApprovalDenied   ApprovalStatus = "denied"
	ApprovalTimedOut ApprovalStatus = "timed_out"
	// ApprovalVoid is a superseded or abandoned approval: no decision.
	ApprovalVoid ApprovalStatus = "void"
)

// ApprovalState is an approval's status; Scope is set when Approved.
type ApprovalState struct {
	Status ApprovalStatus
	Scope  Scope
}

// ApprovalStateOf is the only source of an ApprovalState: q concluded
// with o, zero while pending. A structured question has none.
func ApprovalStateOf(q Question, o Outcome) ApprovalState {
	if q.Kind() != KindApproval {
		return ApprovalState{}
	}
	if o.Pending() {
		return ApprovalState{Status: ApprovalPending}
	}
	switch DecisionOf(q.Kind(), o) {
	case DecisionApproved:
		return ApprovalState{Status: ApprovalApproved, Scope: o.Answer.Verdict.Scope}
	case DecisionDenied:
		return ApprovalState{Status: ApprovalDenied}
	case DecisionTimedOut:
		return ApprovalState{Status: ApprovalTimedOut}
	}
	return ApprovalState{Status: ApprovalVoid}
}

// Ref is the approval q's conclusion lands as: a sharing question lands as
// the one it shares, so one decision is applied once.
func (q Question) Ref() ApprovalRef {
	if s := q.Shares(); s != "" {
		return ApprovalRef{Question: q.Concluder(), Run: q.Run(), ToolCallID: s}
	}
	return ApprovalRef{Question: q.id, Run: q.Run(), ToolCallID: q.ToolCallID()}
}
