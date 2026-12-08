package domain

import (
	"time"
)

type (
	// ItemID is a random identity, never derived from business identity.
	ItemID string
	// KindName is the registered name of a kind, unique per process.
	KindName string
	// DedupeKey is the producer's idempotency key and carries the business
	// identity; empty means no deduplication.
	DedupeKey string
	// AttemptNo counts attempts from 1; 0 means never started. It is also
	// the seq of the AttemptLog.
	AttemptNo int64
	// HolderID is an instance id plus its start epoch; cancel Hints are
	// addressed by it.
	HolderID string
	// WaitGen is the wake generation; it only grows.
	WaitGen int64
)

// ItemState is the state of an Item.
type ItemState int

const (
	Scheduled ItemState = iota + 1
	Running
	Parked
	Succeeded
	Dead
	Cancelled
)

// Terminal reports Succeeded, Dead and Cancelled, which are never left.
func (s ItemState) Terminal() bool { return s == Succeeded || s == Dead || s == Cancelled }

func (s ItemState) String() string {
	switch s {
	case Scheduled:
		return "scheduled"
	case Running:
		return "running"
	case Parked:
		return "parked"
	case Succeeded:
		return "succeeded"
	case Dead:
		return "dead"
	case Cancelled:
		return "cancelled"
	}
	return "invalid"
}

// OutcomeKind is how an attempt ended.
type OutcomeKind int

const (
	OutcomeSucceeded OutcomeKind = iota + 1
	OutcomeFailed
	OutcomeYielded
	OutcomeParked
	OutcomeCancelled
	OutcomeAbandoned
	OutcomeTimedOut
)

func (k OutcomeKind) String() string {
	switch k {
	case OutcomeSucceeded:
		return "succeeded"
	case OutcomeFailed:
		return "failed"
	case OutcomeYielded:
		return "yielded"
	case OutcomeParked:
		return "parked"
	case OutcomeCancelled:
		return "cancelled"
	case OutcomeAbandoned:
		return "abandoned"
	case OutcomeTimedOut:
		return "timed_out"
	}
	return "invalid"
}

// failure reports the kinds that end an attempt without its work done.
func (k OutcomeKind) failure() bool {
	return k == OutcomeFailed || k == OutcomeTimedOut || k == OutcomeAbandoned
}

// Outcome is the result of one attempt. Retryable matters only for Failed;
// Class is a free-form failure class ("panic", ...). Next is allowed only
// with Succeeded and schedules the next run of a periodic item. Recorded is
// set when the handler already ended this attempt with EndTx in a committed
// Tx, so RunAttempt skips its own End.
type Outcome struct {
	Kind      OutcomeKind
	Retryable bool
	Class     string
	Next      *time.Time
	Recorded  bool
}

// spendsRetry reports an outcome that spends one retry: a lease expiry, a
// timeout, or a retryable failure. A non-retryable failure is Dead at once.
func (o Outcome) spendsRetry() bool {
	return o.Kind == OutcomeAbandoned || o.Kind == OutcomeTimedOut || (o.Kind == OutcomeFailed && o.Retryable)
}
