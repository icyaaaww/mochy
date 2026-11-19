package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNewSessionNeedsRef(t *testing.T) {
	if _, err := NewSession(SubjectRef{Issuer: "https://idp.example"}, time.Unix(0, 0)); !errors.Is(err, ErrInvalidSubjectRef) {
		t.Fatalf("empty subject: %v", err)
	}
}

// An unrenewed session ends SessionIdle after it began; at the boundary
// it is already over.
func TestSessionIdleExpiry(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	s, err := NewSession(oidcRef, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Check(t0.Add(SessionIdle - time.Nanosecond)); err != nil {
		t.Fatalf("just before idle expiry: %v", err)
	}
	if err := s.Check(t0.Add(SessionIdle)); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("at idle expiry: %v", err)
	}
}

// Renewal writes at most once per SessionRenewEvery and moves the idle
// expiry; a session used every day still ends SessionMax after it began.
func TestSessionRenewAndAbsoluteExpiry(t *testing.T) {
	t0 := time.Unix(1_000_000, 0)
	s, _ := NewSession(oidcRef, t0)
	if s.Renew(t0.Add(SessionRenewEvery - time.Second)) {
		t.Fatal("renewed within a day of the last renewal")
	}
	at := t0.Add(SessionRenewEvery)
	if !s.Renew(at) || !s.Renewed.Equal(at) {
		t.Fatalf("a day later: renewed %v", s.Renewed)
	}
	if err := s.Check(t0.Add(SessionIdle)); err != nil {
		t.Fatalf("idle window measured from the renewal: %v", err)
	}
	for day := t0; day.Before(t0.Add(SessionMax + 2*SessionRenewEvery)); day = day.Add(SessionRenewEvery) {
		if s.Check(day) != nil {
			break
		}
		s.Renew(day)
	}
	if got := s.ExpiresAt(); !got.Equal(t0.Add(SessionMax)) {
		t.Fatalf("daily use: expires %v; want the absolute %v", got, t0.Add(SessionMax))
	}
	if err := s.Check(t0.Add(SessionMax)); !errors.Is(err, ErrSessionExpired) {
		t.Fatalf("at the absolute expiry: %v", err)
	}
}
