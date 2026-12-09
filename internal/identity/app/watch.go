package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

type watcher struct{ revoked chan struct{} }

// sweepInterval bounds how long an out-of-band session deletion (such as an
// admin SQL DELETE that does not publish RevokedHint) can leave an open stream
// alive without dropping healthy connections. When no sessions are watched,
// reconcile exits immediately with zero database queries.
const sweepInterval = 15 * time.Minute

// WatchRevocations dispatches RevokedHints to WatchSession channels,
// reconciles watched sessions on startup (closing any gap before Subscribe),
// on store.ResyncTopic (dropped hints or transport reconnect), and on a
// low-frequency sweepInterval (catching out-of-band SQL row deletes without
// disconnecting healthy streams). Run it once per process with the process
// ctx; it returns when ctx ends.
func (s *Service) WatchRevocations(ctx context.Context) {
	ch := s.feed.Subscribe(ctx, identity.RevokedHint)
	var (
		retryTimer kernel.Timer
		retryC     <-chan time.Time
		failures   int
	)
	stopRetry := func() {
		if retryTimer != nil {
			retryTimer.Stop()
			retryTimer = nil
			retryC = nil
		}
	}
	defer stopRetry()

	runReconcile := func() {
		if err := s.reconcile(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			stopRetry()
			failures++
			s.log.WarnContext(ctx, "identity: reconcile sessions", "err", err)
			retryTimer = s.clock.NewTimer(kernel.ReadRetryDelay(failures))
			retryC = retryTimer.C()
			return
		}
		failures = 0
		stopRetry()
	}

	// Reconcile any watchers registered between HTTP startup and Subscribe.
	runReconcile()

	sweepTimer := s.clock.NewTimer(sweepInterval)
	defer func() { sweepTimer.Stop() }()

	for {
		select {
		case h, ok := <-ch:
			if !ok {
				return
			}
			switch h.Topic {
			case identity.RevokedHint:
				s.revoke(string(h.Payload))
			case store.ResyncTopic:
				runReconcile()
			}
		case <-retryC:
			retryTimer, retryC = nil, nil
			runReconcile()
		case <-sweepTimer.C():
			runReconcile()
			sweepTimer = s.clock.NewTimer(sweepInterval)
		}
	}
}

func (s *Service) reconcile(ctx context.Context) error {
	s.mu.Lock()
	ids := make([]string, 0, len(s.watchers))
	for id := range s.watchers {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	live, err := s.sessions.Live(ctx, ids, s.clock.Now())
	if err != nil {
		return err
	}
	for _, id := range ids {
		if !live[id] {
			s.revoke(id)
		}
	}
	return nil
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

// WatchSession synchronously registers sessionID for revocation notifications
// and returns a channel closed when the connection must end: at sessionExpires
// (when non-zero), when a RevokedHint or Resync check revokes sessionID, or
// when ctx ends. An empty sessionID with zero sessionExpires returns ctx.Done()
// directly without spawning a watcher goroutine.
func (s *Service) WatchSession(ctx context.Context, sessionID string, sessionExpires time.Time) <-chan struct{} {
	if sessionID == "" && sessionExpires.IsZero() {
		return ctx.Done()
	}
	w := s.register(sessionID)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer s.unregister(sessionID, w)
		s.waitUntil(ctx, sessionExpires, w.revoked)
	}()
	return done
}

// waitUntil re-checks Now on every timer fire, since the wall clock counts
// awake time only. A zero deadline waits indefinitely for ctx or revocation.
func (s *Service) waitUntil(ctx context.Context, deadline time.Time, revoked <-chan struct{}) {
	if deadline.IsZero() {
		select {
		case <-ctx.Done():
		case <-revoked:
		}
		return
	}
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
