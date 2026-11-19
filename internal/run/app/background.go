package app

import (
	"context"
	"time"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// backgroundForeground is the one way a parent's foreground child runs
// move to the background: those due moves, under the
// parent's root lock its caller took. Each child run has its own
// run.attempt item, so the delivery changes without a handoff. It returns
// the children moved and those still in the foreground.
func (s Stores) backgroundForeground(ctx context.Context, es execapp.Unit, parent kernel.ExecID,
	due func(*execdomain.Execution) bool) (moved, kept []*execdomain.Execution, err error) {
	fg, err := s.Exec.ForegroundRunsIn(ctx, es, parent)
	if err != nil {
		return nil, nil, err
	}
	for _, c := range fg {
		if !due(c) {
			kept = append(kept, c)
			continue
		}
		if err := s.Exec.SetDeliveryIn(ctx, es, execapp.SetDeliveryCmd{ID: c.ID(), D: execdomain.Background}); err != nil {
			return nil, nil, err
		}
		moved = append(moved, c)
	}
	return moved, kept, nil
}

// everyChild is send-now's rule: every foreground child moves.
func everyChild(*execdomain.Execution) bool { return true }

// overdue is the deadline's rule: a child moves once it has run in the
// foreground for the window.
func overdue(now time.Time, window time.Duration) func(*execdomain.Execution) bool {
	return func(c *execdomain.Execution) bool { return !now.Before(c.StartedAt().Add(window)) }
}

// backgroundDue moves r's children past their foreground window to the
// background in one Tx fenced by the attempt's lease, its root locked
// first. The attempt holding the lease is the only one that moves
// them on the deadline; the parent drives on, so nothing is woken. It
// returns the children moved and when the earliest one kept is due, zero
// when none is kept.
func (s Stores) backgroundDue(ctx context.Context, r domain.Record, lease kernel.LeaseRef, now time.Time) (moved []kernel.ExecID, next time.Time, err error) {
	err = s.inTx(ctx, func(ctx context.Context, tx store.Tx, _ *actapp.Listing) error {
		moved, next = nil, time.Time{}
		es := s.Exec.Unit(tx)
		root, err := s.lockRun(ctx, es, r)
		if err != nil || root.IsEnded() {
			return err
		}
		ms, kept, err := s.backgroundForeground(ctx, es, root.ID(), overdue(now, r.Config.FgWindow))
		if err != nil {
			return err
		}
		for _, c := range ms {
			moved = append(moved, c.ID())
		}
		for _, c := range kept {
			if at := c.StartedAt().Add(r.Config.FgWindow); next.IsZero() || at.Before(next) {
				next = at
			}
		}
		return nil
	}, store.Fenced(lease))
	return moved, next, err
}
