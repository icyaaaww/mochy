package app

import (
	"encoding/json"
	"time"

	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// QuestionStatus is the ask_user_question status of a question concluded
// with o, pending for the zero Outcome.
func QuestionStatus(o domain.Outcome) string {
	switch o.Kind {
	case "":
		return runevent.QuestionPending
	case domain.OutcomeAnswered:
		return runevent.QuestionAnswered
	case domain.OutcomeTimedOut:
		return runevent.QuestionTimedOut
	case domain.OutcomeSuperseded:
		return runevent.QuestionSuperseded
	}
	return runevent.QuestionCancelled
}

// QuestionStatusEvent is the pending question's ask_user_question value at
// now under presence p: the countdown is set only while nobody watches and
// the user has not started answering. An approval carries its card, which
// is not in the tool's arguments.
func QuestionStatusEvent(q domain.Question, wire string, p domain.Presence, now time.Time) runevent.AskUserQuestion {
	v := runevent.AskUserQuestion{ToolCallID: wire, Status: runevent.QuestionPending, Engaged: q.Engaged(),
		Prompt: ApprovalCard(q)}
	if deadline, window, ok := q.Countdown(p, now); ok {
		left := max(deadline.Sub(now).Milliseconds(), 0)
		v.ExpiresInMS, v.TimeoutMS = &left, window.Milliseconds()
	}
	return v
}

// approvalCard is an approval's card in the ask_user_question prompt shape;
// Kind names what it approves.
type approvalCard struct {
	Kind domain.SubjectKind `json:"kind"`
	domain.ApprovalPrompt
}

// ApprovalCard is q's card as the prompt of its events, nil for a question
// without one.
func ApprovalCard(q domain.Question) json.RawMessage {
	in := q.Intent()
	if in.Approval == nil || in.Subject == nil {
		return nil
	}
	b, _ := json.Marshal(approvalCard{Kind: in.Subject.Kind, ApprovalPrompt: *in.Approval}) // strings only
	return b
}
