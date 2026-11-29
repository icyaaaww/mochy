package app

import (
	"context"
	"errors"
	"time"

	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// startedFact is r's start in activity's terms (D-act-11). ClientRun is
// the admit key, the old client's runId (host/compat/kit.AdmitKey).
func startedFact(r domain.Record, at time.Time) actdomain.Fact {
	return actdomain.RunStarted{Branch: r.Branch, Run: r.ID, ClientRun: string(r.AdmitKey), At: at}
}

// endedFact is r's end with outcome o in activity's terms, with how it
// stopped on its channels.
func endedFact(r domain.Record, o execdomain.Outcome, stop *wire.RunStop) actdomain.Fact {
	return actdomain.RunEnded{Branch: r.Branch, Run: r.ID, Outcome: listOutcome(o), Stop: stop}
}

// listOutcome is how the list shows a run's end: a stop is cancelled, an
// interrupted failure interrupted, any other failure (an exhausted budget
// included, which the old stream ended with RUN_ERROR) failed.
func listOutcome(o execdomain.Outcome) actdomain.RunOutcome {
	switch {
	case o.Status == execdomain.Completed:
		return actdomain.OutcomeCompleted
	case o.Status == execdomain.Cancelled:
		return actdomain.OutcomeCancelled
	case o.FailureKind == runevent.FailureInterrupted:
		return actdomain.OutcomeInterrupted
	}
	return actdomain.OutcomeFailed
}

// maxLineage bounds the walk up a delegation chain.
const maxLineage = 64

// RunGetter reads a run; a missing one is domain.ErrRunNotFound.
type RunGetter interface {
	Origin(ctx context.Context, b kernel.BranchID) (*execapp.SubagentOrigin, error)
	Get(ctx context.Context, id kernel.RunID) (domain.Record, error)
}

// Spawn is where the branch a run delegated by call of parent came from:
// the parent run's branch, the root run's tree and the depth below it. A
// missing parent run has none; a missing source ends the ancestor walk.
func Spawn(ctx context.Context, runs RunGetter, parent kernel.RunID, call domain.ToolCallID) (*actdomain.Spawn, error) {
	p, err := getRun(ctx, runs, parent)
	if err != nil || p == nil {
		return nil, err
	}
	s := &actdomain.Spawn{ParentTree: p.Tree, ParentBranch: p.Branch, ToolCall: string(call), Depth: 1}
	branch := p.Branch
	s.RootTree = p.Tree
	for s.Depth < maxLineage {
		origin, err := runs.Origin(ctx, branch)
		if err != nil {
			return nil, err
		}
		if origin == nil {
			break
		}
		branch, s.RootTree = origin.ParentBranch, origin.ParentTree
		s.Depth++
	}
	return s, nil
}

func getRun(ctx context.Context, runs RunGetter, id kernel.RunID) (*domain.Record, error) {
	r, err := runs.Get(ctx, id)
	if errors.Is(err, domain.ErrRunNotFound) {
		return nil, nil
	}
	return &r, err
}
