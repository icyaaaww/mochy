package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// RevokeMachine revokes a paired machine in one commit: Machine.Revoke,
// the fence of its holder key and the settling of every open call.
func (s *Service) RevokeMachine(ctx context.Context, p kernel.Principal, id kernel.MachineID) error {
	err := s.do(ctx, func(tx Tx) error {
		m, mver, err := s.owned(ctx, tx, p.Owner, id)
		if err != nil {
			return err
		}
		ev, err := m.Revoke(p, s.clock.Now())
		if err != nil {
			return err
		}
		if err := tx.SaveMachine(m, mver); err != nil {
			return err
		}
		if err := tx.FenceLease(domain.LeaseKey(id)); err != nil {
			return err
		}
		hv := domain.HolderView{Machine: id, State: domain.StateRevoked}
		if err := s.settleOpen(ctx, tx, id, hv); err != nil {
			return err
		}
		tx.Emit(MachineTopic(id)) // its holder closes the connection
		tx.Emit(RevokedTopic(ev.Owner))
		return nil
	})
	if err != nil {
		return err
	}
	if _, epoch, ok := s.conns.Get(id); ok {
		if c, ok := s.conns.drop(id, epoch); ok {
			_ = c.Close(CloseRevoked)
		}
	}
	return nil
}

// settleOpen settles every open call of a machine against hv.
func (s *Service) settleOpen(ctx context.Context, tx Tx, id kernel.MachineID, hv domain.HolderView) error {
	calls, err := tx.ListCalls(ctx, CallFilter{Machine: id})
	if err != nil {
		return err
	}
	for _, c := range calls {
		if err := s.settleCall(ctx, tx, c.ID(), hv); err != nil {
			return err
		}
	}
	return nil
}

// settleCall settles one call at its stored version.
func (s *Service) settleCall(ctx context.Context, tx Tx, id domain.CallID, hv domain.HolderView) error {
	c, ver, err := tx.GetCall(ctx, id)
	if err != nil {
		return err
	}
	if _, ok := c.Settle(hv, s.clock.Now()); !ok {
		return nil
	}
	tx.Emit(CallTopic(id))
	return tx.SaveCall(c, ver)
}

// purgeBatch bounds the ended calls one sweep deletes.
const purgeBatch = 100

// Sweep is the periodic machine.sweep job: it records the end of holdings
// whose holder process died, settles the open calls of machines whose
// Grace is over and the calls that are due, and deletes up to purgeBatch
// calls ended more than domain.CallRetention ago.
func (s *Service) Sweep(ctx context.Context) error {
	due, err := s.read.ListDue(ctx, s.clock.Now())
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range due.Machines {
		errs = append(errs, s.do(ctx, func(tx Tx) error { return s.sweepMachine(ctx, tx, id) }))
	}
	for _, id := range due.Calls {
		errs = append(errs, s.do(ctx, func(tx Tx) error {
			c, _, err := tx.GetCall(ctx, id)
			if err != nil {
				return err
			}
			_, hv, err := s.viewOf(ctx, tx, c.MachineID())
			if err != nil {
				return err
			}
			return s.settleCall(ctx, tx, id, hv)
		}))
	}
	before := s.clock.Now().Add(-domain.CallRetention)
	errs = append(errs, s.do(ctx, func(tx Tx) error {
		_, err := tx.PurgeCalls(before, purgeBatch)
		return err
	}))
	return errors.Join(errs...)
}

// sweepMachine records the end of a holding whose holder died unseen, so
// its Grace runs from the sweep that saw it, and settles the open calls
// once the connection is Offline.
func (s *Service) sweepMachine(ctx context.Context, tx Tx, id kernel.MachineID) error {
	m, _, err := tx.GetMachine(ctx, id)
	if err != nil {
		return err
	}
	h, hv, err := s.view(ctx, tx, m)
	if err != nil {
		return err
	}
	if end, ok := m.EndHolding(h, s.clock.Now()); ok {
		if err := tx.EndHolding(id, end); err != nil {
			return err
		}
	}
	if hv.State != domain.StateOffline {
		return nil
	}
	return s.settleOpen(ctx, tx, id, hv)
}
