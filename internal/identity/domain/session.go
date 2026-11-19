package domain

import "time"

// The deployment's session lifetimes: a session ends SessionIdle after its
// last renewal or SessionMax after it began, whichever comes first.
// A request renews it at most once per SessionRenewEvery, so a busy
// session costs one write a day.
const (
	SessionIdle       = 30 * 24 * time.Hour
	SessionMax        = 90 * 24 * time.Hour
	SessionRenewEvery = 24 * time.Hour
)

// Session is a deployment session: a provider proved who the subject is
// at login, and every later request carries the session's token. The
// token itself is never kept; the store holds only its hash. Email is
// what the provider reported at login, for the old userinfo answer.
type Session struct {
	Ref           SubjectRef
	Email         string
	EmailVerified bool
	Created       time.Time
	Renewed       time.Time
}

// NewSession begins a session for ref at now.
func NewSession(ref SubjectRef, now time.Time) (Session, error) {
	if err := ref.validate(); err != nil {
		return Session{}, err
	}
	return Session{Ref: ref, Created: now, Renewed: now}, nil
}

// ExpiresAt is when the session ends unless it is renewed first.
func (s Session) ExpiresAt() time.Time {
	idle, abs := s.Renewed.Add(SessionIdle), s.Created.Add(SessionMax)
	if idle.Before(abs) {
		return idle
	}
	return abs
}

// Check returns ErrSessionExpired at or after ExpiresAt.
func (s Session) Check(now time.Time) error {
	if !now.Before(s.ExpiresAt()) {
		return ErrSessionExpired
	}
	return nil
}

// Renew moves the idle expiry to now when the last renewal is at least
// SessionRenewEvery old; false means there is nothing to write.
func (s *Session) Renew(now time.Time) bool {
	if now.Sub(s.Renewed) < SessionRenewEvery {
		return false
	}
	s.Renewed = now
	return true
}
