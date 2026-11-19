package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// AttemptEnd is what work tells the hook when an attempt of a work item
// ends, in work's Tx and before it releases the lease. Final is true when
// the item reached a terminal state; TimedOut when the attempt ran out of
// time; Lost when its holder stopped responding and work took it back.
type AttemptEnd struct {
	Item     workdomain.ItemID
	Lease    kernel.LeaseRef
	Final    bool
	Canceled bool
	TimedOut bool
	Lost     bool
}

// Abandon closes the execution bound to a finally ended work item that
// nobody ended: it opens a gen when the dead attempt never did, seals
// interrupted (timed_out when the last attempt ran out of time, cancelled
// when a cancel was requested) and ends it with its foreground subtree,
// in u. A background execution whose holder was lost ends with
// LostOutcome, a pending cancel or not: the worker, not the stop, is why
// it ended (old executionEnd).
// in u. A run's root is left to the run's own give-up, which ends it in
// the same work Tx with the run's closing writes (run's Terminal hook).
func (s *Service) Abandon(ctx context.Context, u Unit, end AttemptEnd) error {
	if !end.Final {
		return nil
	}
	e, v, err := u.Executions().ByWorkItem(ctx, end.Item)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil || e.IsEnded() || e.Kind() == domain.KindRun {
		return err
	}
	o := domain.InterruptedOutcome("attempt abandoned")
	if end.TimedOut {
		o = domain.TimedOutOutcome("attempt timed out")
	}
	switch {
	case end.Lost && e.Delivery() == domain.Background:
		o = domain.LostOutcome(e.ID(), e.Label().Tool)
	case end.Canceled || e.State() == domain.StateStopping:
		r := e.CancelReason()
		if r == "" {
			r = domain.UserStop
		}
		o = domain.Outcome{Status: domain.Cancelled, Reason: string(r)}
	}
	return s.sealUnder(ctx, u, e, v, end.Lease, o, domain.ResultRef{}, nil, true)
}
