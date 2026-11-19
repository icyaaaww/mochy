package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/identity"
)

type watcher struct{ revoked chan struct{} }

// WatchRevocations dispatches RevokedHints to WatchSession channels. Run it
// once per process with the process ctx; it returns when ctx ends. A Resync
// re-checks nothing: StreamMaxAge bounds a connection whose Hint was lost.
func (s *Service) WatchRevocations(ctx context.Context) {
	for h := range s.feed.Subscribe(ctx, identity.RevokedHint) {
		if h.Topic == identity.RevokedHint {
			s.revoke(string(h.Payload))
		}
	}
}

func (s *Service) revoke(sessionID string) {
	s.mu.Lock()
	set := s.watchers[sessionID]
	delete(s.watchers, sessionID)
	s.mu.Unlock()
	for w := range set {
		close(w.revoked)
	}
}

func (s *Service) register(sessionID string) *watcher {
	w := &watcher{revoked: make(chan struct{})}
	if sessionID == "" {
		return w
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	set := s.watchers[sessionID]
	if set == nil {
		set = make(map[*watcher]struct{})
		s.watchers[sessionID] = set
	}
	set[w] = struct{}{}
	return w
}

func (s *Service) unregister(sessionID string, w *watcher) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if set := s.watchers[sessionID]; set != nil {
		delete(set, w)
		if len(set) == 0 {
			delete(s.watchers, sessionID)
		}
	}
}

// WatchSession returns a channel closed when the connection must end: at
// min(sessionExpires, Now+StreamMaxAge), when a RevokedHint for sessionID
// arrives, or when ctx ends. An empty sessionID is never revoked by Hint; a
// zero sessionExpires is bounded by StreamMaxAge alone.
func (s *Service) WatchSession(ctx context.Context, sessionID string, sessionExpires time.Time) <-chan struct{} {
	deadline := s.clock.Now().Add(StreamMaxAge)
	if !sessionExpires.IsZero() && sessionExpires.Before(deadline) {
		deadline = sessionExpires
	}
	w := s.register(sessionID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer s.unregister(sessionID, w)
		s.waitUntil(ctx, deadline, w.revoked)
	}()
	return done
}

// waitUntil re-checks Now on every timer fire, since the wall clock counts
// awake time only.
func (s *Service) waitUntil(ctx context.Context, deadline time.Time, revoked <-chan struct{}) {
	for {
		d := deadline.Sub(s.clock.Now())
		if d <= 0 {
			return
		}
		t := s.clock.NewTimer(d)
		select {
		case <-t.C():
		case <-ctx.Done():
			t.Stop()
			return
		case <-revoked:
			t.Stop()
			return
		}
	}
}
