package domain

import (
	"fmt"
	"time"
)

// Status is where a record is in its lifecycle.
type Status string

const (
	StatusOpen        Status = "open"
	StatusInterrupted Status = "interrupted"
	StatusCompleted   Status = "completed"
	StatusFailed      Status = "failed"
	StatusCancelled   Status = "cancelled"
)

// Terminal reports whether s is final: Usage and Outcome never change again.
func (s Status) Terminal() bool {
	return s == StatusCompleted || s == StatusFailed || s == StatusCancelled
}

// Outcome is how an attempted request ended.
type Outcome string

const (
	OutcomeCompleted = Outcome(StatusCompleted)
	OutcomeFailed    = Outcome(StatusFailed)
	OutcomeCancelled = Outcome(StatusCancelled)
)

// Finish is one reported end of a request; two Finishes are the same when
// SameFinish says so.
type Finish struct {
	Outcome Outcome
	Usage   TokenUsage
}

// SameFinish reports whether a and b record the same end.
func SameFinish(a, b Finish) bool { return a == b }

func (f Finish) validate() error {
	switch f.Outcome {
	case OutcomeCompleted, OutcomeFailed, OutcomeCancelled:
	default:
		return fmt.Errorf("%w: outcome %q", ErrInvalidUsage, f.Outcome)
	}
	return f.Usage.validateReported()
}

// EventKind names a record change. Events are internal (D-usage-6).
type EventKind string

const (
	UsageBegun       EventKind = "usage_begun"
	UsageFinished    EventKind = "usage_finished"
	UsageInterrupted EventKind = "usage_interrupted"
	UsageUpgraded    EventKind = "usage_upgraded"
)

// State is a record's (Status, TokenUsage) at one point; Status "" means
// the record did not exist.
type State struct {
	Status Status
	Usage  TokenUsage
}

// Transition is one record change, the input of RollupDeltas.
type Transition struct {
	From, To    State
	Attribution Attribution
	StartedAt   time.Time
}

// Change is what a command that changed the record returns.
type Change struct {
	Event      EventKind
	Transition Transition
}
