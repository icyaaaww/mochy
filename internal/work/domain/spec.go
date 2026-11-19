package domain

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"time"
)

// BackoffPolicy is exponential backoff between Base and Cap.
type BackoffPolicy struct {
	Base time.Duration
	Cap  time.Duration
}

// MaxPayload bounds an item's payload; larger inputs belong in business
// storage.
const MaxPayload = 1 << 20

// KindSpec is the policy of a kind; NewItem copies it onto the item, so a
// later change reaches only items enqueued after it. MaxAttempts is the
// retry budget: a lease expiry, a timeout and a retryable failure each
// spend one, and the item is Dead when it would exceed MaxAttempts; 0
// retries nothing, so the first of them ends the item.
// Timeout 0 means no deadline; Retention 0 keeps the terminal item forever.
// KeepKey keeps the DedupeKey taken after the item ends, until it is
// purged: enqueuing the same payload again returns the ended item, another
// payload is ErrConflict. Without it an ended item frees its key. FenceKey
// derives the lease key of an item; nil means "work:"+ItemID.
type KindSpec struct {
	MaxAttempts int
	Backoff     BackoffPolicy
	Timeout     time.Duration
	Retention   time.Duration
	KeepKey     bool
	FenceKey    func(id ItemID, payload []byte) string
}

// ValidateSpec requires the backoff to be positive with Base <= Cap, and
// MaxAttempts, Timeout and Retention not negative.
func ValidateSpec(s KindSpec) error {
	switch {
	case s.MaxAttempts < 0:
		return fmt.Errorf("%w: negative MaxAttempts", ErrInvalidSpec)
	case s.Backoff.Base <= 0, s.Backoff.Cap <= 0:
		return fmt.Errorf("%w: non-positive value", ErrInvalidSpec)
	case s.Timeout < 0, s.Retention < 0:
		return fmt.Errorf("%w: negative duration", ErrInvalidSpec)
	case s.Backoff.Base > s.Backoff.Cap:
		return fmt.Errorf("%w: backoff base %v > cap %v", ErrInvalidSpec, s.Backoff.Base, s.Backoff.Cap)
	}
	return nil
}

// FenceKeyFor returns the fence key of a new item.
func FenceKeyFor(s KindSpec, id ItemID, payload []byte) (string, error) {
	key := "work:" + string(id)
	if s.FenceKey != nil {
		key = s.FenceKey(id, payload)
	}
	if key == "" {
		return "", fmt.Errorf("%w: %q", ErrInvalidFenceKey, key)
	}
	return key, nil
}

// Backoff is the wait before retry number failures (from 1): base is
// Base*2^(failures-1) and the wait falls in [base, 2*base], both capped at
// Cap. The point in that range is fixed by the item id and failure count,
// so a retry is deterministic yet items failing together spread out.
func Backoff(p BackoffPolicy, failures int, id ItemID) time.Duration {
	base := p.Base
	for i := 1; i < failures && base < p.Cap; i++ {
		base *= 2
	}
	base = min(base, p.Cap)
	span := min(2*base, p.Cap) - base
	if span <= 0 {
		return base
	}
	h := fnv.New64a()
	h.Write([]byte(id))
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(failures))
	h.Write(n[:])
	return base + time.Duration(h.Sum64()%uint64(span+1))
}

// ValidateOutcome checks an outcome reported to End: Next only with
// Succeeded or Parked (a park with a deadline reruns at it), and Abandoned
// is reserved for TakeOver.
func ValidateOutcome(o Outcome) error {
	switch o.Kind {
	case OutcomeSucceeded, OutcomeParked:
		return nil
	case OutcomeFailed, OutcomeYielded, OutcomeCancelled, OutcomeTimedOut:
		if o.Next != nil {
			return fmt.Errorf("%w: Next with %v", ErrInvalidOutcome, o.Kind)
		}
		return nil
	case OutcomeAbandoned:
		return fmt.Errorf("%w: abandoned is recorded only by takeover", ErrInvalidOutcome)
	}
	return fmt.Errorf("%w: kind %d", ErrInvalidOutcome, int(o.Kind))
}

// OverDeadline reports that the holder should end the attempt as TimedOut;
// an attempt without a deadline never is.
func OverDeadline(a Attempt, now time.Time) bool {
	return !a.Deadline.IsZero() && !now.Before(a.Deadline)
}
