package app

import (
	"context"
	"sync"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// registry is the process-local index of open attempts by lease. An
// attempt enters it when its OpenAttemptIn commits and leaves it when it
// stops.
type registry struct {
	mu   sync.Mutex
	live map[kernel.LeaseRef]*Attempt
}

func (r *registry) add(a *Attempt) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live == nil {
		r.live = map[kernel.LeaseRef]*Attempt{}
	}
	r.live[a.lease] = a
}

// remove drops a only if it is still the entry of its lease.
func (r *registry) remove(a *Attempt) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.live[a.lease] == a {
		delete(r.live, a.lease)
	}
}

func (r *registry) get(lease kernel.LeaseRef) (*Attempt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.live[lease]
	return a, ok
}

// byExec is the open attempt of exec, whatever its lease.
func (r *registry) byExec(exec kernel.ExecID) (*Attempt, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, a := range r.live {
		if a.exec == exec {
			return a, true
		}
	}
	return nil, false
}

// Live is the attempt this process holds open under lease.
func (s *Service) Live(lease kernel.LeaseRef) (*Attempt, bool) {
	return s.reg.get(lease)
}

// EmitEvent writes payload as one Data chunk of the current round of the
// attempt open under lease and returns its cursor. A lease with no open
// attempt in this process, including one whose GenStart has not committed
// yet, is domain.ErrNoGenStart.
func (s *Service) EmitEvent(lease kernel.LeaseRef, payload []byte) (kernel.Cursor, error) {
	return s.emitEvent(lease, false, nil, payload)
}

// EmitHeld is EmitEvent for a frame that announces state the caller's Tx
// writes: the chunk is neither flushed nor shown live until the attempt's
// next cut (CutRoundIn, EndIn) commits it with that state. Chunks written
// meanwhile wait behind it, so the stream keeps its order. The caller's
// Tx runs under CutTx, which settles them when it fails for good.
func (s *Service) EmitHeld(lease kernel.LeaseRef, payload []byte) (kernel.Cursor, error) {
	return s.emitEvent(lease, true, nil, payload)
}

// EmitHeldIn is EmitHeld scoped to u's Tx: when an earlier try of the Tx
// rolled back after staging held frames, a rerun in a fresh Tx drops those
// frames before numbering its own, so retries neither lose nor duplicate
// events.
func (s *Service) EmitHeldIn(u Unit, lease kernel.LeaseRef, payload []byte) (kernel.Cursor, error) {
	return s.emitEvent(lease, true, u.Tx(), payload)
}

func (s *Service) emitEvent(lease kernel.LeaseRef, hold bool, tx store.Tx, payload []byte) (kernel.Cursor, error) {
	a, ok := s.Live(lease)
	if !ok {
		return kernel.Cursor{}, domain.ErrNoGenStart
	}
	// Round and seq are read under the attempt lock that numbers the chunk,
	// so a concurrent emitter cannot shift the returned cursor.
	var seq int64
	err := a.write(hold, tx, func(h domain.StreamHead) ([]domain.Chunk, error) {
		cs, err := domain.Emit(h, a.fence, a.lease, h.Round, [][]byte{payload})
		if err == nil {
			seq = cs[0].Seq
		}
		return cs, err
	})
	if err != nil {
		return kernel.Cursor{}, err
	}
	return kernel.Cursor{Gen: lease.Gen, Offset: seq}, nil
}

// OpenRound writes the Round chunk that opens round after node after on the
// attempt open under lease and returns its cursor; EmitEvent numbers later
// chunks with round. Errors are those of EmitEvent, plus
// domain.ErrRoundRegress for a round below the open one.
func (s *Service) OpenRound(lease kernel.LeaseRef, round int, after kernel.NodeID) (kernel.Cursor, error) {
	a, ok := s.Live(lease)
	if !ok {
		return kernel.Cursor{}, domain.ErrNoGenStart
	}
	var seq int64
	err := a.write(false, nil, func(h domain.StreamHead) ([]domain.Chunk, error) {
		c, err := domain.OpenRound(h, a.fence, a.lease, round, after)
		seq = c.Seq
		return []domain.Chunk{c}, err
	})
	if err != nil {
		return kernel.Cursor{}, err
	}
	return kernel.Cursor{Gen: lease.Gen, Offset: seq}, nil
}

// OpenToolStream opens the attempt of a tool execution under the lease its
// Start acquired, continuing after the head with no parent.
func (s *Service) OpenToolStream(ctx context.Context, exec kernel.ExecID, lease kernel.LeaseRef) (*Attempt, error) {
	return s.OpenAttempt(ctx, exec, lease, 0, false, nil)
}
