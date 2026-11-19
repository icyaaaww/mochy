package fakeup

import "sync"

// gate holds a reply before one of its chunks until released.
type gate struct {
	reached     chan struct{}
	released    chan struct{}
	reachOnce   sync.Once
	releaseOnce sync.Once
}

func (g *gate) reach()   { g.reachOnce.Do(func() { close(g.reached) }) }
func (g *gate) release() { g.releaseOnce.Do(func() { close(g.released) }) }

func (s *Server) gateLocked(name string) *gate {
	g, ok := s.gates[name]
	if !ok {
		g = &gate{reached: make(chan struct{}), released: make(chan struct{})}
		s.gates[name] = g
	}
	return g
}

// Reached is closed once a reply holding at gate name got there.
func (s *Server) Reached(name string) (<-chan struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.gates[name]
	if !ok {
		return nil, ErrUnknownGate
	}
	return g.reached, nil
}

// Release lets the reply held at gate name continue.
func (s *Server) Release(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.gates[name]
	if !ok {
		return ErrUnknownGate
	}
	g.release()
	return nil
}

// Calls counts the chat requests that reached lane.
func (s *Server) Calls(lane string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.reqs {
		if r.Lane == lane {
			n++
		}
	}
	return n
}
