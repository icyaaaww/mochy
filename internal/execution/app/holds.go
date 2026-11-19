package app

import (
	"context"
	"sync"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// Holds is store.Process's Hold verbatim.
type Holds interface {
	Hold(ctx context.Context, key string) (held context.Context, done func())
}

var _ Holds = (store.Process)(nil)

// execHolds are the Holds of the exec keys this process takes (D-r2-1):
// each Acquire takes its own Hold before it runs in its Tx. The Hold ends
// when Acquire fails, when the Tx ends without commit (Tx.Done before its
// OnCommit; a key whose commit landed unseen then falls to the store's
// reconciliation), or after commit when no attempt opened under it in the
// same Tx; an attempt that did keeps it until it stops.
type execHolds struct {
	h  Holds
	mu sync.Mutex
	m  map[pendingKey]*execHold // taken in a Tx that has not committed
}

type pendingKey struct {
	tx  store.Tx
	key string
}

type execHold struct {
	opened bool // an attempt keeps it
	done   func()
}

// AcquireExecIn takes exec's own key in u as this process, Held for the
// attempt opened under it in the same Tx (see execHolds). A key whose
// holder lives is store.ErrLeaseHeld.
func (s *Service) AcquireExecIn(u Unit, exec kernel.ExecID) (kernel.LeaseRef, error) {
	return s.acquire(u, kernel.ExecFenceKey(exec))
}

// acquire Holds key and Acquires it in u's Tx as this process.
func (s *Service) acquire(u Unit, key string) (kernel.LeaseRef, error) {
	tx := u.Tx()
	h := s.holds.take(key)
	ref, err := s.d.Leases.Acquire(tx, key)
	if err != nil {
		h.done()
		return ref, err
	}
	s.holds.pend(tx, key, h)
	u.OnCommit(func() { s.holds.committed(tx, key) })
	return ref, nil
}

func (x *execHolds) take(key string) *execHold {
	held, done := x.h.Hold(context.Background(), key)
	h := &execHold{done: sync.OnceFunc(done)}
	// A self-stop ends the Hold with the identity: the attempts and tool
	// processes stop on their own Held ctx, and the store waits for every
	// Hold before it registers a new identity.
	context.AfterFunc(held, h.done)
	return h
}

// pend records h as taken in tx until tx commits; a tx that ends first
// ends h.
func (x *execHolds) pend(tx store.Tx, key string, h *execHold) {
	k := pendingKey{tx, key}
	x.mu.Lock()
	if x.m == nil {
		x.m = map[pendingKey]*execHold{}
	}
	x.m[k] = h
	x.mu.Unlock()
	go func() {
		<-tx.Done()
		x.mu.Lock()
		pending := x.m[k] == h
		if pending {
			delete(x.m, k)
		}
		x.mu.Unlock()
		if pending {
			h.done()
		}
	}()
}

// committed ends the Hold key's Acquire took in tx, unless an attempt
// opened under it in tx keeps it.
func (x *execHolds) committed(tx store.Tx, key string) {
	k := pendingKey{tx, key}
	x.mu.Lock()
	h := x.m[k]
	delete(x.m, k)
	x.mu.Unlock()
	if h != nil && !h.opened {
		h.done()
	}
}

// keep hands the Hold of lease's Acquire in tx to an attempt opened in the
// same Tx; the attempt calls the returned func when it stops. A lease
// taken in another Tx or process has no Hold here: nil.
func (x *execHolds) keep(tx store.Tx, lease kernel.LeaseRef) func() {
	x.mu.Lock()
	defer x.mu.Unlock()
	h := x.m[pendingKey{tx, lease.Key}]
	if h == nil {
		return nil
	}
	h.opened = true
	return h.done
}
