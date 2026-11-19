package fakeoai

import "sync"

// Gate is a blocking point inside a scripted reply. The handler signals
// Reached when it arrives and then waits until Release is called, the
// request context ends, or the server closes.
type Gate struct {
	reached     chan struct{}
	release     chan struct{}
	reachOnce   sync.Once
	releaseOnce sync.Once
}

// NewGate returns a gate that holds every handler reaching it until Release.
func NewGate() *Gate {
	return &Gate{reached: make(chan struct{}), release: make(chan struct{})}
}

// Reached is closed once a handler has arrived at the gate.
func (g *Gate) Reached() <-chan struct{} { return g.reached }

// Release lets the waiting handler continue. It is safe to call more than once.
func (g *Gate) Release() { g.releaseOnce.Do(func() { close(g.release) }) }

// wait reports whether the handler may continue; false means it must abandon
// the reply because the client left or the server is closing.
func (g *Gate) wait(clientGone, serverDone <-chan struct{}) bool {
	g.reachOnce.Do(func() { close(g.reached) })
	select {
	case <-g.release:
		return true
	case <-clientGone:
		return false
	case <-serverDone:
		return false
	}
}
