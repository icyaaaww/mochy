package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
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
	var send func() error
	err := s.doWithStore(ctx, func(tx Tx, stx store.Tx) error {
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
		now := s.clock.Now()
		if !now.Before(c.Deadline()) {
			return s.settleCall(ctx, tx, cid, hv)
		}
		op, sealed, _, err := c.Dispatch(hv, now)
		if err != nil {
			return err
		}
		var headers http.Header
		if len(sealed) > 0 {
			if headers, err = s.sealer.Open(cid, sealed); err != nil {
				return err
			}
		}
		// A retry may find the call canceled. Only the committed attempt
		// can hand the sender its payload, after the transaction ends.
		stx.OnCommit(func() {
			send = func() error {
				return conn.SendCall(ctx, cid, op, headers, epoch, c.Deadline().Sub(s.clock.Now()))
			}
		})
		tx.Emit(CallTopic(cid))
		return tx.SaveCall(c, ver)
	})
	if errors.Is(err, ErrConflict) {
		return nil // another dispatcher, a cancel or a settle took the call first
	}
	if err != nil || send == nil {
		return err
	}
	return send()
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
	h, err := s.read.Holding(ctx, id)
	if err != nil {
		return err
	}
	m, _, err := s.read.GetMachine(ctx, id)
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
	_, send, machine, err := s.cancelCallRecord(ctx, id)
	if err != nil || !send {
		return err
	}
	return s.sendCancel(ctx, machine, id)
}

// cancelCallRecord transitions id to its canceled state in storage without
// performing network I/O. It reports whether the call was never dispatched to
// a daemon (!c.WasDispatched()) and whether a cancel frame should be sent to
// machine. Because WasDispatched is monotonic, notDispatched stays true even
// if another cancel path already transitioned a queued call to CallEndedState.
func (s *Service) cancelCallRecord(ctx context.Context, id domain.CallID) (notDispatched, send bool, machine kernel.MachineID, err error) {
	err = s.do(ctx, func(tx Tx) error {
		notDispatched, send, machine = false, false, ""
		c, ver, err := tx.GetCall(ctx, id)
		if err != nil {
			return err
		}
		before := c.State()
		_, wantSend := c.Cancel(s.clock.Now())
		notDispatched = !c.WasDispatched()
		if c.State() == before {
			return nil
		}
		send, machine = wantSend, c.MachineID()
		tx.Emit(CallTopic(id))
		if send {
			tx.Emit(MachineTopic(machine)) // whoever holds it sends it
		}
		return tx.SaveCall(c, ver)
	})
	if err != nil {
		return false, false, "", err
	}
	return notDispatched, send, machine, nil
}

// sendCancel delivers a cancel frame immediately when this process holds
// machine's connection; the daemon dedupes against any follow-up hint.
func (s *Service) sendCancel(ctx context.Context, machine kernel.MachineID, id domain.CallID) error {
	if c, _, ok := s.conns.Get(machine); ok {
		return c.SendCancel(ctx, id)
	}
	return nil
}

// sendCancelDetached delivers a cancel frame to a locally held connection
// asynchronously within cancelTimeout; on failure it logs and lets the machine
// topic hint or settlement finish the call.
func (s *Service) sendCancelDetached(ctx context.Context, machine kernel.MachineID, id domain.CallID) {
	c, done := s.cancelContext(ctx, cancelTimeout)
	defer done()
	if err := s.sendCancel(c, machine, id); err != nil {
		slog.WarnContext(ctx, "machine: send cancel of an abandoned call", "call_id", id, "err", err)
	}
}
