package app

import (
	"context"
	"errors"
	"time"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
)

// GiveUp is a run.attempt item whose retry budget ran out, with the lease
// work reacquired to close it; TimedOut when its last attempt ran out of
// time.
type GiveUp struct {
	Run      kernel.RunID
	Lease    kernel.LeaseRef
	TimedOut bool
}

// EndScope is what ending a run reads through, and Tx the Tx it ends in:
// nil for the run end's own Tx. FailAbandonedRunIn takes it so the caller
// can bind it all to its own Tx.
type EndScope struct {
	Runs interface {
		Get(ctx context.Context, id kernel.RunID) (domain.Record, error)
	}
	Branches BranchReader
	Tx       store.Tx
}

// scope is the EndScope of u's own reads, ending in a Tx of its own.
func (u *Attempts) scope() EndScope {
	return EndScope{Runs: u.runs, Branches: u.branches}
}

// ScopeIn is the EndScope bound to tx, a Tx work opened: run's repositories
// and the conversation in tx, ending in tx.
func (u *Attempts) ScopeIn(tx store.Tx) EndScope {
	return EndScope{Runs: u.stores.BindRuns(tx), Branches: u.branchesIn(tx), Tx: tx}
}

// FailAbandonedRun ends a run that work gave up on, so it stops holding the
// branch's writer slot: failed, or timed out when its last attempt ran out
// of time. A committed cancellation turns it into stopped. Execution's
// Abandon leaves a run's root to this end.
func (u *Attempts) FailAbandonedRun(ctx context.Context, g GiveUp) error {
	return u.FailAbandonedRunIn(ctx, u.scope(), g)
}

// FailAbandonedRunIn is FailAbandonedRun reading and writing only through s.
func (u *Attempts) FailAbandonedRunIn(ctx context.Context, s EndScope, g GiveUp) error {
	r, err := s.Runs.Get(ctx, g.Run)
	if err != nil || r.Ended() {
		return err
	}
	o := domain.Failed(runevent.FailureInternal)
	if g.TimedOut {
		o = domain.TimedOut()
	}
	_, err = u.endRun(ctx, s, r, g.Lease, ending{outcome: o}, false)
	return err
}

// stopEndTimeout bounds the stopped end's commit, which outlives the
// attempt ctx a user stop cancelled.
const stopEndTimeout = 10 * time.Second

// endRun commits e. When the run end finds a cancellation committed since
// the attempt read it, the run is re-read and ends stopped instead. A
// stopped end is the one last write a user stop allows under the lease, so
// it commits on a ctx of its own: on the cancelled one it would fail and
// leave the run to Abandon, which seals the stream without the attempt's
// unflushed chunks. Before that it reads which stop reached the attempt
// off ctx's cause, for an end whose stop record was never written.
func (u *Attempts) endRun(ctx context.Context, s EndScope, r domain.Record, lease kernel.LeaseRef, e ending, canceled bool) (AttemptResult, error) {
	if e.outcome.Status == execdomain.Cancelled {
		e.stoppedBy = execdomain.StoppedBy(context.Cause(ctx))
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), stopEndTimeout)
		defer cancel()
	}
	err := u.commitEnd(ctx, s, r, lease, e)
	if errors.Is(err, ErrCanceled) && !canceled {
		if r, err = s.Runs.Get(ctx, r.ID); err != nil {
			return AttemptResult{}, err
		}
		if r.Ended() {
			return AttemptResult{Kind: ResultDone}, nil
		}
		return u.endRun(ctx, s, r, lease, ending{outcome: domain.Stopped()}, true)
	}
	if err != nil {
		return AttemptResult{}, err
	}
	return AttemptResult{Kind: ResultDone, Ended: s.Tx == nil}, nil
}

func (u *Attempts) commitEnd(ctx context.Context, s EndScope, r domain.Record, lease kernel.LeaseRef, e ending) error {
	plan := RunEndPlan{Run: r, Lease: lease, Outcome: e.outcome, FinishReason: e.finishReason, Stop: e.stop,
		StoppedBy: e.stoppedBy}
	if s.Tx != nil {
		return u.stores.EndRunIn(ctx, s.Tx, plan)
	}
	return u.stores.EndRun(ctx, plan)
}
