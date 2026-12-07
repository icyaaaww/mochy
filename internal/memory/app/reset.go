package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// resetTakeover is the takeover delay for a memory.reset item if the request
// process dies before finishing root deletion.
const resetTakeover = 45 * time.Second

// Reset cancels any active librarian maintenance run, atomically increments
// reset_epoch (fencing all in-flight writes), wipes v2 & legacy pipeline state
// while preserving closed branch gates and historical cursor rows for rollback,
// clears vector embeddings, and empties the owner's memory root.
func (s *Service) Reset(ctx context.Context, o kernel.OwnerID) error {
	ctx = context.WithoutCancel(ctx)
	const scope = domain.DefaultScopeID
	var (
		item      workdomain.ItemID
		activeRun kernel.RunID
		epoch     int64
	)
	err := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		item, activeRun, epoch = "", "", 0
		repos := s.d.Bind(tx)
		if err := repos.V2.LockScope(o, scope); err != nil {
			return err
		}
		if err := repos.State.LockUser(o); err != nil {
			return err
		}
		if busy, err := s.resetBusy(ctx, tx, o); err != nil || busy {
			if err == nil {
				err = ErrBusy
			}
			return err
		}
		st, found, err := repos.V2.GetState(o, scope)
		if err != nil {
			return err
		}
		if found {
			activeRun = st.ActiveRunID
		}
		epoch, err = repos.V2.ResetScope(o, scope)
		if err != nil {
			return err
		}
		if err := repos.State.Clear(o); err != nil {
			return err
		}
		if s.d.Work == nil {
			return nil
		}
		payload, err := encodeTask(Task{Owner: o, ScopeID: scope, Epoch: epoch})
		if err != nil {
			return err
		}
		item, _, err = s.d.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{
			Kind:    KindReset,
			Key:     ownerKey(o),
			Payload: payload,
			Due:     s.d.Clock.Now().Add(resetTakeover),
		})
		return err
	})
	if err != nil {
		return err
	}
	s.cancelRun(ctx, o, activeRun)
	vecErr := s.d.Vectors.ReplaceScope(ctx, o, scope, &epoch, nil)
	if errors.Is(vecErr, domain.ErrEpochMismatch) {
		vecErr = nil
	}
	emptied := s.emptyRoot(ctx, o, scope, epoch, item, true)
	if errors.Is(emptied, domain.ErrEpochMismatch) {
		emptied = nil
	}
	voidErr := s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if emptied != nil || vecErr != nil || item == "" || s.d.Work == nil {
			return nil
		}
		err := s.d.Work.VoidTx(ctx, tx, workapp.ItemRef{ID: item})
		if errors.Is(err, workdomain.ErrNotVoidable) || errors.Is(err, workdomain.ErrTerminal) {
			return nil
		}
		return err
	})
	return errors.Join(vecErr, emptied, voidErr)
}

func (s *Service) resetBusy(ctx context.Context, tx store.Tx, o kernel.OwnerID) (bool, error) {
	if s.d.Work == nil {
		return false, nil
	}
	items, err := s.d.Work.LiveTx(ctx, tx, KindReset, string(o))
	if err != nil {
		return false, err
	}
	for _, it := range items {
		if it.Key == ownerKey(o) {
			return true, nil
		}
	}
	return false, nil
}

// ResetItem completes a reset whose request process did not finish emptying the root.
func (s *Service) ResetItem(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalidOutcome
	}
	vecErr := s.d.Vectors.ReplaceScope(ctx, t.Owner, t.ScopeID, &t.Epoch, nil)
	if errors.Is(vecErr, domain.ErrEpochMismatch) {
		return succeededOutcome
	}
	emptied := s.emptyRoot(ctx, t.Owner, t.ScopeID, t.Epoch, in.ItemID, false)
	if errors.Is(emptied, domain.ErrEpochMismatch) {
		return succeededOutcome
	}
	stateErr := s.d.DB.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		repos := s.d.Bind(tx)
		if err := repos.V2.LockScope(t.Owner, t.ScopeID); err != nil {
			return err
		}
		st, _, err := repos.V2.GetState(t.Owner, t.ScopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch == t.Epoch {
			if err := repos.State.LockUser(t.Owner); err != nil {
				return err
			}
			return repos.State.Clear(t.Owner)
		}
		return nil
	}, store.Fenced(in.Lease))
	if err := errors.Join(vecErr, emptied, stateErr); err != nil {
		return s.failed(ctx, err)
	}
	return succeededOutcome
}

// ResetEnded is the end of a reset item, voided by the reset that finished or
// out of retries, in the Tx that ends it. The reset's own Tx already advanced
// reset_epoch and cleared the v2 state; this clears the previous release's
// state whatever the root holds, unless a later reset has taken over.
func (s *Service) ResetEnded(_ context.Context, tx store.Tx, payload []byte) error {
	t, err := ParseTask(payload)
	if err != nil {
		return err
	}
	repos := s.d.Bind(tx)
	if err := repos.V2.LockScope(t.Owner, t.ScopeID); err != nil {
		return err
	}
	st, _, err := repos.V2.GetState(t.Owner, t.ScopeID)
	if err != nil || st.ResetEpoch != t.Epoch {
		return err
	}
	if err := repos.State.LockUser(t.Owner); err != nil {
		return err
	}
	return repos.State.Clear(t.Owner)
}

// verifyResetActive verifies that expectedEpoch is still current and, when a
// durable KindReset item is tracked, that the reset item is still live (and,
// for the inline HTTP Reset caller, has not already been taken over by
// ResetItem). Returning ErrEpochMismatch stops paused or superseded callers
// from deleting files created after the reset finished.
func (s *Service) verifyResetActive(ctx context.Context, o kernel.OwnerID, scopeID string, expectedEpoch int64, item workdomain.ItemID, fromRequest bool) error {
	return s.d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		repos := s.d.Bind(tx)
		st, _, err := repos.V2.GetState(o, scopeID)
		if err != nil {
			return err
		}
		if st.ResetEpoch != expectedEpoch {
			return domain.ErrEpochMismatch
		}
		if s.d.Work == nil || item == "" {
			return nil
		}
		live, err := s.d.Work.LiveTx(ctx, tx, KindReset, string(o))
		if err != nil {
			return err
		}
		for _, it := range live {
			if it.ID == item {
				if fromRequest && it.Started {
					return domain.ErrEpochMismatch
				}
				return nil
			}
		}
		return domain.ErrEpochMismatch
	})
}
