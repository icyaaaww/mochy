package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// SetDeliveryCmd turns an execution background. Item names the
// continuation work item enqueued earlier in the same Tx, when the
// execution has none yet. Attempt is the attempt writing the stream under
// the exec key; its unflushed chunks are written under its lease and the
// lease is released, so the continuation's claim Acquires the next gen.
// Handle is the opaque continuation handle stored with the result slot.
type SetDeliveryCmd struct {
	ID      kernel.ExecID
	D       domain.Delivery
	Item    workdomain.ItemID
	Attempt *Attempt
	Handle  []byte
}

// SetDelivery runs SetDeliveryIn in its own Tx.
func (s *Service) SetDelivery(ctx context.Context, c SetDeliveryCmd) error {
	return s.do(ctx, func(u Unit) error { return s.SetDeliveryIn(ctx, u, c) })
}

// SetDeliveryIn is the one-way foreground to background CAS. When it binds
// the work item (Handoff) the order is fixed: bind, cut and write the rest
// under the old lease, release it, save, store the handle. After commit the
// old attempt is closed.
func (s *Service) SetDeliveryIn(ctx context.Context, u Unit, c SetDeliveryCmd) error {
	repo := u.Executions()
	e, v, err := repo.Get(ctx, c.ID)
	if err != nil {
		return err
	}
	parent, _, err := parentOf(ctx, u, e)
	if err != nil {
		return err
	}
	ev, changed, err := e.SetDelivery(parent, c.D, c.Item)
	if err != nil || !changed {
		return err
	}
	if ev.Handoff {
		if c.Attempt == nil || c.Attempt.exec != c.ID {
			return ErrHandoverRequired
		}
		if err := s.CutRoundIn(ctx, u, c.Attempt); err != nil {
			return err
		}
		if err := s.d.Leases.Release(u.Tx(), c.Attempt.lease); err != nil {
			return err
		}
		a := c.Attempt
		u.OnCommit(func() { a.stop(ErrAttemptClosed) })
	}
	if err := repo.Save(ctx, e, v, ev); err != nil {
		return err
	}
	if c.Handle != nil {
		return repo.SetHandle(ctx, c.ID, c.Handle)
	}
	return nil
}

// ErrHandoverRequired: binding a work item needs the attempt that holds
// the exec-key lease, so the lease can be handed over.
var ErrHandoverRequired = errors.New("execution: handover needs the writing attempt")

// ClaimDelivery runs ClaimDeliveryIn in its own Tx.
func (s *Service) ClaimDelivery(ctx context.Context, child kernel.ExecID, route domain.Route) error {
	return s.do(ctx, func(u Unit) error { return s.ClaimDeliveryIn(ctx, u, child, route) })
}

// ClaimDeliveryIn marks child's result delivered along route, once. The
// ToParent path calls it in the round Tx that records the result.
func (s *Service) ClaimDeliveryIn(ctx context.Context, u Unit, child kernel.ExecID, route domain.Route) error {
	e, v, err := u.Executions().Get(ctx, child)
	if err != nil {
		return err
	}
	parent, _, err := parentOf(ctx, u, e)
	if err != nil {
		return err
	}
	ev, err := e.ClaimDelivery(parent, route)
	if err != nil {
		return err
	}
	return u.Executions().Save(ctx, e, v, ev)
}

// ReadResult reads the result slot; it has only persisted state.
func (s *Service) ReadResult(ctx context.Context, id kernel.ExecID) (st Settlement, err error) {
	err = s.do(ctx, func(u Unit) error {
		st, err = u.Executions().Settlement(ctx, id)
		return err
	})
	return st, err
}
