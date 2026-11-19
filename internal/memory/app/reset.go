package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// resetTakeover is when a reset whose request did not finish it is
// completed by memory.reset, the old reset task's lease.
const resetTakeover = 45 * time.Second

// Reset empties the owner's memory root and clears the pipeline state
// (outputs, watermarks, readiness count, pacing, baseline), keeping every
// conversation and session mode, so eligible sessions are learned again.
// It shares the owner's consolidation lane: a running consolidation or
// another reset makes it ErrBusy. A queued consolidation is ended, and
// every job queued before it ends without writing. The state is cleared
// even when emptying fails, so the request can be repeated at once; a
// memory.reset item queued with it completes a reset whose request did not
// finish.
func (s *Service) Reset(ctx context.Context, o kernel.OwnerID) error {
	ctx = context.WithoutCancel(ctx)
	var item workdomain.ItemID
	err := s.inTx(ctx, o, func(tx store.Tx, r StateRepo) error {
		if busy, err := s.lane(ctx, tx, o); err != nil || busy {
			if err == nil {
				err = ErrBusy
			}
			return err
		}
		if err := r.Clear(o); err != nil {
			return err
		}
		e, err := r.Epoch(o)
		if err != nil {
			return err
		}
		payload, err := encode(Task{Owner: o, Epoch: e})
		if err != nil {
			return err
		}
		item, _, err = s.d.Work.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: KindReset, Key: ownerKey(o), Payload: payload,
			Due: s.d.Clock.Now().Add(resetTakeover)})
		return err
	})
	if err != nil {
		return err
	}
	emptied := s.emptyRoot(ctx, o)
	err = s.inTx(ctx, o, func(tx store.Tx, r StateRepo) error {
		if err := r.Clear(o); err != nil {
			return err
		}
		if emptied != nil {
			return nil
		}
		err := s.d.Work.VoidTx(ctx, tx, workapp.ItemRef{ID: item})
		if errors.Is(err, workdomain.ErrNotVoidable) || errors.Is(err, workdomain.ErrTerminal) {
			return nil
		}
		return err
	})
	return errors.Join(emptied, err)
}

// lane reports the owner's lane busy, ending a queued consolidation that
// never started; one waiting to retry ends on the epoch the reset moves.
func (s *Service) lane(ctx context.Context, tx store.Tx, o kernel.OwnerID) (bool, error) {
	if busy, err := s.live(ctx, tx, KindReset, o); err != nil || busy {
		return busy, err
	}
	items, err := s.d.Work.LiveTx(ctx, tx, KindConsolidate, string(o))
	if err != nil {
		return false, err
	}
	for _, it := range items {
		if it.Key != ownerKey(o) {
			continue
		}
		if it.Running {
			return true, nil
		}
		if !it.Started {
			if err := s.d.Work.VoidTx(ctx, tx, workapp.ItemRef{ID: it.ID}); err != nil && !errors.Is(err, workdomain.ErrNotVoidable) {
				return false, err
			}
		}
	}
	return false, nil
}

func (s *Service) live(ctx context.Context, tx store.Tx, kind workdomain.KindName, o kernel.OwnerID) (bool, error) {
	items, err := s.d.Work.LiveTx(ctx, tx, kind, string(o))
	for _, it := range items {
		if it.Key == ownerKey(o) {
			return true, err
		}
	}
	return false, err
}

// ResetItem completes a reset whose request did not finish: it empties the
// root again and clears the state, fenced by the item's lease.
func (s *Service) ResetItem(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
	t, err := ParseTask(in.Payload)
	if err != nil {
		return invalid
	}
	emptied := s.emptyRoot(ctx, t.Owner)
	err = s.inTx(ctx, t.Owner, func(_ store.Tx, r StateRepo) error { return r.Clear(t.Owner) }, store.Fenced(in.Lease))
	if err = errors.Join(emptied, err); err != nil {
		return fail(err)
	}
	return succeeded
}

// ResetEnded is the end of a reset out of retries, in the Tx that ends
// it: the state is cleared whatever the root holds.
func (s *Service) ResetEnded(_ context.Context, tx store.Tx, payload []byte) error {
	t, err := ParseTask(payload)
	if err != nil {
		return err
	}
	r := s.d.Bind(tx).State
	if err := r.LockUser(t.Owner); err != nil {
		return err
	}
	return r.Clear(t.Owner)
}
