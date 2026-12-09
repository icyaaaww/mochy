package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// CancelCmd stops an execution on behalf of Owner.
type CancelCmd struct {
	Owner      kernel.OwnerID
	ID         kernel.ExecID
	Reason     domain.CancelReason
	PublicOnly bool
}

// CancelResult is the state Cancel left: Early when the stop was recorded
// before the execution exists; Outcome is set once it has ended, which
// makes a repeated Cancel return the terminal state.
type CancelResult struct {
	Early   bool
	State   domain.State
	Outcome domain.Outcome
}

// Cancel is the only stop entry, for every reason (D-r4-2). Another
// owner's execution is ErrNotFound. The stop commits in one Tx: the row
// becomes stopping, its work item is voided when it never started and
// woken otherwise, and the attempt running it stops through its process's
// StopWatch; this process's own stop before it writes (cancelOne). Its
// foreground descendants end with it, in the Tx that ends it (EndTree). A
// stop whose Tx fails before that still stops the attempts this process
// runs for the execution under Owner, and the error is returned: a storage
// failure never keeps the owner's run going here. A stop the store answers
// (refused) stops nothing.
func (s *Service) Cancel(ctx context.Context, c CancelCmd) (res CancelResult, err error) {
	authorized := !c.PublicOnly
	err = s.do(ctx, func(u Unit) error {
		res, err = s.cancelIn(ctx, u, c, &authorized)
		return err
	})
	if err != nil && !refused(err) {
		switch {
		case authorized:
			s.stops.stoppedFor(c.ID, c.Owner, c.Reason)
		case c.PublicOnly:
			s.stops.stoppedPublicFor(c.ID, c.Owner, c.Reason)
		}
	}
	return res, err
}

// refused is a stop the store answered rather than failed to record: it
// names nothing the caller may stop, a root claimed only to queue, or a
// reason that is not one.
func refused(err error) bool {
	return errors.Is(err, ErrNotFound) || errors.Is(err, ErrStartClaimed) || errors.Is(err, domain.ErrInvalidExecution)
}

// CancelIn records the stop of one execution in u, its root locked first.
// An absent ID gets an
// EarlyStop under the caller's owner; one that started meanwhile is a
// conflict, so the retry cancels the row. Ended or already cancelling is a no-op.
func (s *Service) CancelIn(ctx context.Context, u Unit, c CancelCmd) (CancelResult, error) {
	return s.cancelIn(ctx, u, c, nil)
}

func (s *Service) cancelIn(ctx context.Context, u Unit, c CancelCmd, authorized *bool) (CancelResult, error) {
	if err := u.Executions().LockRoots(ctx, []kernel.ExecID{c.ID}); err != nil {
		return CancelResult{}, err
	}
	e, v, err := u.Executions().Get(ctx, c.ID)
	if errors.Is(err, ErrNotFound) {
		started, err := u.EarlyStops().Record(ctx, c.Owner, c.ID, c.Reason)
		switch {
		case err != nil:
			return CancelResult{}, err
		case started:
			return CancelResult{}, ErrConflict
		}
		return CancelResult{Early: true}, nil
	}
	if err != nil {
		return CancelResult{}, err
	}
	if !domain.CanAccess(e, c.Owner) {
		return CancelResult{}, ErrNotFound
	}
	if c.PublicOnly {
		hidden, err := s.isHiddenRoot(ctx, u, e.Root())
		if err != nil {
			return CancelResult{}, err
		}
		if hidden {
			return CancelResult{}, ErrNotFound
		}
	}
	if authorized != nil {
		*authorized = true
	}
	if err := s.cancelOne(ctx, u, e, v, c.Reason); err != nil {
		return CancelResult{}, err
	}
	res := CancelResult{State: e.State()}
	if e.IsEnded() {
		res.Outcome = e.Outcome()
	}
	return res, nil
}

// cancelOne marks e stopping and stops what drives it in the same Tx: a
// never-started work item is voided, any other live one woken, so a parked
// holder wakes and reads the stopping row; a peer's StopWatch has the Hint.
// The attempts this process runs for e stop first, before the row is
// written: the caller holds e's root lock, which every end takes before it
// reads e, so their own end waits for this Tx and reads its record, and a
// slow or failed record never keeps them going (code:chat#73). A stopped
// attempt ends cancelled with or without the record, which only says why:
// a try of this Tx that is redone, or never commits, still stopped it.
func (s *Service) cancelOne(ctx context.Context, u Unit, e *domain.Execution, v Version, r domain.CancelReason) error {
	ev, changed, err := e.RequestCancel(r, s.d.Clock.Now())
	if err != nil || !changed {
		return err
	}
	s.stops.stopped(ev.ExecID, r)
	if err := u.Executions().Save(ctx, e, v, ev); err != nil {
		return err
	}
	if ev.WorkItemID != "" {
		if err := s.stopWork(ctx, u, ev.WorkItemID); err != nil {
			return err
		}
	}
	return nil
}

// sleep waits for a wake, a Resync included; false when ctx is done.
// Nothing polls (D-r2-8).
func (s *Service) sleep(ctx context.Context, wake <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-wake:
	}
	return true
}

// CancelDeletedIn stops, in u, each of roots that lives, for a deleted
// branch or tree (code:execution#81), with every live descendant reached
// over a background edge: reason Deleted, which is not a user stop, so no
// queued input is withdrawn. The caller locked roots first.
// Foreground descendants end with their parent (EndTree). Only
// owner's executions are touched; an absent root is skipped. It returns
// the executions it moved to stopping, in order; their holders stop
// through the StopWatch once u commits.
func (s *Service) CancelDeletedIn(ctx context.Context, u Unit, owner kernel.OwnerID, roots []kernel.ExecID) ([]kernel.ExecID, error) {
	var out []kernel.ExecID
	seen := map[kernel.ExecID]bool{}
	cancel := func(id kernel.ExecID) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		e, v, err := u.Executions().Get(ctx, id)
		if errors.Is(err, ErrNotFound) || (err == nil && !domain.CanAccess(e, owner)) {
			return nil
		}
		if err != nil {
			return err
		}
		live := e.State() == domain.StateLive
		if err := s.cancelOne(ctx, u, e, v, domain.Deleted); err != nil {
			return err
		}
		if live {
			out = append(out, id)
		}
		return nil
	}
	for _, root := range roots {
		if err := cancel(root); err != nil {
			return nil, err
		}
		desc, err := u.Executions().Descendants(ctx, root)
		if err != nil {
			return nil, err
		}
		for _, r := range desc {
			if r.State != domain.StateLive || r.Delivery != domain.Background {
				continue
			}
			if err := cancel(r.Child); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// LockRoots locks, in u, the root executions of ids in id order:
// a Tx that touches an execution tree calls it first, after the fence
// check. It writes nothing on SQLite, whose one writer is the lock.
func (s *Service) LockRoots(ctx context.Context, u Unit, ids ...kernel.ExecID) error {
	return u.Executions().LockRoots(ctx, ids)
}

// LiveBranchRunsIn lists, in u, owner's run executions on bs that have not
// ended or still keep a live descendant, in id order.
func (s *Service) LiveBranchRunsIn(ctx context.Context, u Unit, owner kernel.OwnerID, bs []kernel.BranchID) ([]kernel.ExecID, error) {
	return u.Executions().LiveBranchRuns(ctx, owner, bs)
}
