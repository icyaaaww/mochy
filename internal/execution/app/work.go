package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// ErrBadPayload: the item payload is not one of execution's; retrying
// cannot fix it.
var ErrBadPayload = errors.New("execution: bad job payload")

// stopWork voids the work item an execution is bound to when it never
// started and wakes it otherwise, in u's Tx. An ended item is left alone.
func (s *Service) stopWork(ctx context.Context, u Unit, item workdomain.ItemID) error {
	ref := workapp.RefID(item)
	err := s.d.Work.VoidTx(ctx, u.Tx(), ref)
	if errors.Is(err, workdomain.ErrNotVoidable) {
		err = s.d.Work.WakeTx(ctx, u.Tx(), ref, s.d.Clock.Now())
	}
	if errors.Is(err, workdomain.ErrTerminal) {
		return nil
	}
	return err
}

// WakeIn wakes the work item that drives e now, in u's Tx: a parked run
// whose question concluded, or whose input arrived, runs again. An
// execution without an item, or whose item already ended, has nothing to
// wake.
func (s *Service) WakeIn(ctx context.Context, u Unit, e kernel.ExecID) error {
	x, err := s.GetIn(ctx, u, e)
	if err != nil || x.Work() == "" {
		return err
	}
	err = s.d.Work.WakeTx(ctx, u.Tx(), workapp.RefID(x.Work()), s.d.Clock.Now())
	if errors.Is(err, workdomain.ErrTerminal) {
		return nil
	}
	return err
}
