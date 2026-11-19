// Package domain holds the rules of durable work: the Item aggregate and its
// state machine, the AttemptLog, the ClaimableView and the
// Classify, Backoff and FenceKeyFor services. Every command is a pure
// function of its arguments; time comes in as a parameter.
package domain

import "errors"

var (
	// ErrUnknownKind: the kind is not registered.
	ErrUnknownKind = errors.New("work: unknown kind")
	// ErrInvalidSpec: a KindSpec has a non-positive backoff, a negative
	// MaxAttempts, Timeout or Retention, or Base > Cap.
	ErrInvalidSpec = errors.New("work: invalid kind spec")
	// ErrInvalidItem: NewItem got an empty id or payload, or a snapshot is
	// inconsistent.
	ErrInvalidItem = errors.New("work: invalid item")
	// ErrPayloadTooLarge: a payload is over MaxPayload.
	ErrPayloadTooLarge = errors.New("work: payload too large")
	// ErrConflict: a KeepKey kind already holds the DedupeKey with another
	// payload.
	ErrConflict = errors.New("work: dedupe key conflict")
	// ErrInvalidFenceKey: a fence key is empty.
	ErrInvalidFenceKey = errors.New("work: invalid fence key")
	// ErrInvalidOutcome: Next outside Succeeded, Abandoned outside TakeOver,
	// or an unknown outcome kind.
	ErrInvalidOutcome = errors.New("work: invalid outcome")
	// ErrNotDue: Claim before Due.
	ErrNotDue = errors.New("work: item not due")
	// ErrNotClaimable: Claim on a non-Scheduled item or TakeOver on a
	// non-Running one.
	ErrNotClaimable = errors.New("work: item not claimable")
	// ErrFenceMismatch: the lease key is not the item's FenceKey.
	ErrFenceMismatch = errors.New("work: fence key mismatch")
	// ErrStaleAttempt: a zombie holder, a repeated takeover or a gap in the
	// attempt sequence.
	ErrStaleAttempt = errors.New("work: stale attempt")
	// ErrTerminal: the item is Succeeded, Dead or Cancelled. Unless its kind
	// keeps the key, the owner re-arms by enqueuing again under the same
	// DedupeKey.
	ErrTerminal = errors.New("work: item is terminal")
	// ErrNotVoidable: Void on an item that started an attempt or is not
	// Scheduled; the caller wakes it instead.
	ErrNotVoidable = errors.New("work: item cannot be voided")
)
