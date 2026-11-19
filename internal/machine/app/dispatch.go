package app

import (
	"context"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// DispatchQueued sends the Queued calls of a machine this process holds.
func (s *Service) DispatchQueued(ctx context.Context, id kernel.MachineID) error {
	c, epoch, ok := s.conns.Get(id)
	if !ok {
		return nil
	}
	calls, err := s.read.ListCalls(ctx, CallFilter{Machine: id, States: []domain.CallState{domain.CallQueuedState}})
	if err != nil {
		return err
	}
	var errs []error
	for _, call := range calls {
		errs = append(errs, s.dispatchOne(ctx, c, id, epoch, call.ID()))
	}
	return errors.Join(errs...)
}

// dispatchOne marks a Queued call Dispatched under a lease check, so a
// superseded process cannot dispatch (D-machine-app-18), then sends it.
func (s *Service) dispatchOne(ctx context.Context, conn Conn, id kernel.MachineID, epoch domain.Epoch, cid domain.CallID) error {
	var (
		send    bool
		op      domain.Op
		headers http.Header
		call    *domain.Call
	)
	err := s.do(ctx, func(tx Tx) error {
		if err := tx.CheckLease(leaseRef(id, epoch)); err != nil {
			return err
		}
		c, ver, err := tx.GetCall(ctx, cid)
		if err != nil {
			return err
		}
		if c.State() != domain.CallQueuedState {
			return nil
		}
		// The lease check passed: this process holds the connection.
		hv := domain.HolderView{Machine: id, State: domain.StateConnected, Epoch: epoch}
		if !s.clock.Now().Before(c.Deadline()) {
			return s.settleCall(ctx, tx, cid, hv)
		}
		sealed, _, err := c.Dispatch(hv, s.clock.Now())
		if err != nil {
			return err
		}
		if len(sealed) > 0 {
			if headers, err = s.sealer.Open(cid, sealed); err != nil {
				return err
			}
		}
		send, op, call = true, c.Op(), c
		tx.Emit(CallTopic(cid))
		return tx.SaveCall(c, ver)
	})
	if errors.Is(err, ErrConflict) {
		return nil // another dispatcher, a cancel or a settle took the call first
	}
	if err != nil || !send {
		return err
	}
	return conn.SendCall(ctx, cid, op, headers, epoch, call.Deadline().Sub(s.clock.Now()))
}

// resendCancels sends cancel frames for the calls of id whose cancel was
// requested, whichever process asked and whichever holder dispatched
// them; the daemon dedupes and ignores calls it does not have.
func (s *Service) resendCancels(ctx context.Context, id kernel.MachineID) error {
	c, _, ok := s.conns.Get(id)
	if !ok {
		return nil
	}
	calls, err := s.read.ListCalls(ctx, CallFilter{Machine: id, States: []domain.CallState{domain.CallCancelRequestedState}})
	if err != nil {
		return err
	}
	var errs []error
	for _, call := range calls {
		errs = append(errs, c.SendCancel(ctx, call.ID()))
	}
	return errors.Join(errs...)
}

// OnMachineHint reacts to a hint on the machine topic of the connection
// of epoch: it closes the connection when this process no longer holds it,
// else dispatches the queued calls and sends the pending cancels. Every
// hint for the machine's holder goes to that topic, so it reaches whoever
// holds the connection now.
func (s *Service) OnMachineHint(ctx context.Context, id kernel.MachineID, epoch domain.Epoch) error {
	if !s.heldHere(id, epoch) {
		return nil
	}
	m, _, err := s.read.GetMachine(ctx, id)
	if err != nil {
		return err
	}
	h, err := s.read.Holding(ctx, id)
	if err != nil {
		return err
	}
	if m.Revoked() || h.Epoch != epoch || !h.Held {
		reason := CloseSuperseded
		if m.Revoked() {
			reason = CloseRevoked
		}
		if c, ok := s.conns.drop(id, epoch); ok {
			_ = c.Close(reason)
		}
		return nil
	}
	return errors.Join(s.DispatchQueued(ctx, id), s.resendCancels(ctx, id))
}

// CancelCall cancels a call. A Queued call ends at once; a Dispatched one
// waits for the daemon's report after the cancel frame reaches the
// machine's holder, hinted on its topic.
func (s *Service) CancelCall(ctx context.Context, id domain.CallID) error {
	var send bool
	var machine kernel.MachineID
	err := s.do(ctx, func(tx Tx) error {
		c, ver, err := tx.GetCall(ctx, id)
		if err != nil {
			return err
		}
		before := c.State()
		if _, send = c.Cancel(s.clock.Now()); c.State() == before {
			return nil
		}
		machine = c.MachineID()
		tx.Emit(CallTopic(id))
		if send {
			tx.Emit(MachineTopic(machine)) // whoever holds it sends it
		}
		return tx.SaveCall(c, ver)
	})
	if err != nil || !send {
		return err
	}
	// Held here: send it at once, not after the hint; the daemon dedupes.
	if c, _, ok := s.conns.Get(machine); ok {
		return c.SendCancel(ctx, id)
	}
	return nil
}
