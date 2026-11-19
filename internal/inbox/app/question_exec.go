package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// KindQuestionTimeout is the work kind that times a question out; its
// DedupeKey and payload are the QuestionID. The name predates inbox owning
// it and is kept: items of it are stored.
const KindQuestionTimeout workdomain.KindName = "run.question_timeout"

// QuestionExec is the question execution of q: a question is its
// execution, as a run is its root execution, so the two share one id.
func QuestionExec(q domain.QuestionID) kernel.ExecID { return kernel.ExecID(q) }

// QuestionOutcome is how a question concluded, read from its execution:
// zero while it is live, its result slot once ended. A question its run's
// end interrupted has an empty slot and reads as abandoned by the run's
// end, the old "run ended" text.
func QuestionOutcome(ended bool, result execdomain.ResultRef) (domain.Outcome, error) {
	if !ended {
		return domain.Outcome{}, nil
	}
	if len(result.Inline) == 0 {
		return domain.Abandoned(ReasonRunEnded), nil
	}
	var o domain.Outcome
	if err := json.Unmarshal(result.Inline, &o); err != nil {
		return domain.Outcome{}, fmt.Errorf("inbox: question result: %w", err)
	}
	return o, nil
}

// questionEnd is the execution outcome and result slot of a question
// concluded with o.
func questionEnd(o domain.Outcome) (execdomain.Outcome, execdomain.ResultRef, error) {
	b, err := json.Marshal(o)
	if err != nil {
		return execdomain.Outcome{}, execdomain.ResultRef{}, err
	}
	out := execdomain.Outcome{Status: execdomain.Completed}
	switch o.Kind {
	case domain.OutcomeTimedOut:
		out = execdomain.TimedOutOutcome("the user did not answer")
	case domain.OutcomeSuperseded:
		out = execdomain.Outcome{Status: execdomain.Cancelled, Reason: string(execdomain.Superseded)}
	case domain.OutcomeAbandoned:
		out = execdomain.Outcome{Status: execdomain.Cancelled, Reason: o.Reason}
	}
	return out, execdomain.ResultRef{Inline: b}, nil
}

// ConcludeIn ends question q of the run whose root branch is root with o,
// in l's Tx, under its root's lock: the first conclusion to commit wins, by
// the execution's CAS, and it is listed as settled. concluded is false when
// q had already ended or was never started; nothing is written then. It
// does not wake the asking run: the caller is that run's own end or stop,
// or wakes it itself.
func ConcludeIn(ctx context.Context, exec *execapp.Service, l *actapp.Listing, q domain.QuestionID, root kernel.BranchID, o domain.Outcome) (bool, error) {
	u, id := exec.Unit(l.Tx()), QuestionExec(q)
	if err := exec.LockRoots(ctx, u, id); err != nil {
		return false, err
	}
	e, err := exec.GetIn(ctx, u, id)
	if errors.Is(err, execapp.ErrNotFound) || err == nil && e.IsEnded() {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	out, result, err := questionEnd(o)
	if err != nil {
		return false, err
	}
	if err := exec.EndTree(ctx, u, id, kernel.LeaseRef{}, out, result); err != nil {
		return false, err
	}
	l.Add(actdomain.QuestionSettled{Question: actdomain.QuestionID(q), RootBranch: root})
	return true, nil
}

// questionParent is the execution that asked q: it is woken when q
// concludes. ok is false when q's execution is gone.
func questionParent(ctx context.Context, exec *execapp.Service, tx store.Tx, q domain.QuestionID) (kernel.ExecID, bool, error) {
	e, err := exec.GetIn(ctx, exec.Unit(tx), QuestionExec(q))
	if errors.Is(err, execapp.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return e.Parent(), true, nil
}
