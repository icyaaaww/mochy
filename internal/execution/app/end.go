package app

import (
	"context"
	"fmt"

	"github.com/mochyai/mochy/internal/execution/domain"
)

// CutRoundIn writes the attempt's unflushed chunks in u, so a round's
// chunks commit with its history. u's commit acknowledges them; a u that
// ends without commit gives them back for the next cut.
func (s *Service) CutRoundIn(ctx context.Context, u Unit, a *Attempt) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return s.cutIn(ctx, u, a)
}

// cutIn is CutRoundIn for a caller that holds a.mu. The held chunks follow
// the batcher's in the same Append, at most once per Tx. An empty cut can
// leave chunks below a.head in a flush still in flight; a durable tail
// short of a.head is then ErrSeqConflict, and the caller's retry waits for
// that flush to land.
func (s *Service) cutIn(ctx context.Context, u Unit, a *Attempt) error {
	if a.heldTx != nil && a.heldTx != u.Tx() {
		a.dropHolds()
	}
	cs, expected, err := s.d.Batcher.Cut(u.Tx(), a.exec)
	if err != nil {
		return err
	}
	held := a.held
	if a.heldIn == u.Tx() {
		held = after(held, a.heldTo)
	}
	if len(cs) == 0 && len(held) > 0 {
		expected = held[0].Seq - 1
	}
	if cs = append(cs, held...); len(cs) > 0 {
		if err := u.Stream().Append(ctx, a.exec, expected, a.lease, cs); err != nil {
			return err
		}
		a.wroteHeld(u, held)
		return nil
	}
	d, err := u.Stream().Head(ctx, a.exec)
	if err == nil && d.Tail < a.head.Tail {
		err = fmt.Errorf("%w: stream %s durable at %d, attempt at %d", ErrSeqConflict, a.exec, d.Tail, a.head.Tail)
	}
	return err
}

// End runs EndIn in its own Tx.
func (s *Service) End(ctx context.Context, a *Attempt, o domain.Outcome, result domain.ResultRef) error {
	return s.do(ctx, func(u Unit) error { return s.EndIn(ctx, u, a, o, result) })
}
