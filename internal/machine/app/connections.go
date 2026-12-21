package app

import (
	"context"
	"sync"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// Connections is the in-process table of daemon connections this process
// holds, plus the in-memory waiters of Local call bodies.
type Connections struct {
	mu      sync.Mutex
	held    map[kernel.MachineID]heldConn
	waiters map[domain.CallID]*waiter
}

// heldConn is one connection with the Hold of its holder key and the
// subscription to its machine topic: held ends when the process stops
// itself or the entry leaves the table; done ends the Hold, the
// subscription and held.
type heldConn struct {
	epoch domain.Epoch
	conn  Conn
	held  context.Context
	wake  <-chan struct{}
	done  func()
}

// newHeldConn also ends the Hold when the process stops itself, whether or
// not KeepHolding runs, so the store's re-registration is not held up.
func newHeldConn(epoch domain.Epoch, c Conn, held context.Context, wake <-chan struct{}, release func()) heldConn {
	release = sync.OnceFunc(release)
	context.AfterFunc(held, release)
	held, cancel := context.WithCancelCause(held)
	return heldConn{epoch: epoch, conn: c, held: held, wake: wake, done: func() {
		cancel(ErrLeaseLost)
		release()
	}}
}

func newConnections() *Connections {
	return &Connections{held: map[kernel.MachineID]heldConn{}, waiters: map[domain.CallID]*waiter{}}
}

// put records conn as the holder of epoch, Held by held and done and woken
// by wake, and returns the connection it replaces, which the caller
// closes. The replaced entry's Hold, or this one's when it lost, ends.
func (t *Connections) put(id kernel.MachineID, epoch domain.Epoch, c Conn, held context.Context, wake <-chan struct{}, done func()) Conn {
	t.mu.Lock()
	defer t.mu.Unlock()
	old, had := t.held[id]
	if had && old.epoch > epoch {
		done()
		return c
	}
	t.held[id] = newHeldConn(epoch, c, held, wake, done)
	if had {
		old.done()
	}
	if had && old.conn != c {
		return old.conn
	}
	return nil
}

// heldCtx is the Hold ctx and the machine-topic wakeups of id's connection
// at epoch.
func (t *Connections) heldCtx(id kernel.MachineID, epoch domain.Epoch) (context.Context, <-chan struct{}, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.held[id]
	if !ok || h.epoch != epoch {
		return nil, nil, false
	}
	return h.held, h.wake, true
}

// Get returns the connection held for id and its epoch.
func (t *Connections) Get(id kernel.MachineID) (Conn, domain.Epoch, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.held[id]
	return h.conn, h.epoch, ok
}

// drop removes the entry for id if it is still at epoch.
func (t *Connections) drop(id kernel.MachineID, epoch domain.Epoch) (Conn, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	h, ok := t.held[id]
	if !ok || h.epoch != epoch {
		return nil, false
	}
	delete(t.held, id)
	h.done()
	return h.conn, true
}

// Held lists the machines held now with their epochs.
func (t *Connections) Held() map[kernel.MachineID]domain.Epoch {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[kernel.MachineID]domain.Epoch, len(t.held))
	for id, h := range t.held {
		out[id] = h.epoch
	}
	return out
}

// Count returns the number of machines currently held by this process.
func (t *Connections) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.held)
}

func (t *Connections) addWaiter(id domain.CallID, w *waiter) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waiters[id] = w
}

func (t *Connections) waiter(id domain.CallID) (*waiter, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	w, ok := t.waiters[id]
	return w, ok
}

func (t *Connections) removeWaiter(id domain.CallID, w *waiter) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.waiters[id] == w {
		delete(t.waiters, id)
	}
	w.close()
}

// waiterBuffer bounds how far memory delivery may run ahead of the reader;
// past it the body switches to the log.
const waiterBuffer = 256

// waiter is the in-process reader of one Local call body. Once closed,
// every later frame of the call goes to the log, so order is kept.
type waiter struct {
	machine kernel.MachineID
	epoch   domain.Epoch
	mu      sync.Mutex
	buf     []domain.BodyChunk
	last    kernel.Seq
	closed  bool
	notify  chan struct{}
}

func newWaiter(id kernel.MachineID, epoch domain.Epoch) *waiter {
	return &waiter{machine: id, epoch: epoch, notify: make(chan struct{}, 1)}
}

// deliver hands ch to the reader; false means the frame must go to the log.
// A resent chunk already delivered counts as delivered.
func (w *waiter) deliver(ch domain.BodyChunk) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if ch.Seq <= w.last {
		return true
	}
	if w.closed || len(w.buf) >= waiterBuffer {
		w.closed = true
		return false
	}
	w.buf, w.last = append(w.buf, ch), ch.Seq
	select {
	case w.notify <- struct{}{}:
	default:
	}
	return true
}

// take returns the buffered chunks; closed reports that no more will come.
func (w *waiter) take() (chunks []domain.BodyChunk, closed bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	chunks, w.buf = w.buf, nil
	return chunks, w.closed
}

func (w *waiter) close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
}
