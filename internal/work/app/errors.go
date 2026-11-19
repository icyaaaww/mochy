// Package app holds the work use cases (one type each), ItemRef, the kind
// Registry, the cancel-cause sentinels and the ports Items, Hints and
// Handler. It owns no storage: work/data implements the ports.
package app

import (
	"errors"

	"github.com/mochyai/mochy/internal/store"
)

var (
	// ErrNotFound: an ItemRef resolves to no item ({Kind, Key} to no live
	// one).
	ErrNotFound = errors.New("work: item not found")
	// ErrInvalidRef: an ItemRef sets neither or both of ID and {Kind, Key}.
	ErrInvalidRef = errors.New("work: invalid item ref")
)

// Cancel causes. A handler tells them apart with context.Cause. On
// ErrTimedOut or ErrDraining it may make one last write
// with a short independent ctx under in.Lease (D-work-27). On
// store.ErrProcessStopped, the process's self-stop, or after a write
// returned ErrLeaseLost, it writes nothing more: the attempt ends as a
// crash does and the next holder takes it over from what was committed.
var (
	ErrTimedOut = errors.New("work: attempt timed out")
	ErrDraining = errors.New("work: process draining")
	// ErrLeaseLost is store.ErrLeaseLost: a fenced write of a lease that
	// moved on returns it.
	ErrLeaseLost = store.ErrLeaseLost
)
