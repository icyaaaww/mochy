// Package app holds the execution use cases, the ports they call, the
// Settlement and status views and the in-process LiveHub. Use cases that
// can join a composite transaction have an In form taking a Unit; the plain
// form runs it in one Tx of its own.
package app

import (
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

var (
	// ErrNotFound: no such execution, or one the caller may not see.
	ErrNotFound = errors.New("execution: not found")
	// ErrExists: Create on an ExecID that already exists.
	ErrExists = errors.New("execution: exists")
	// ErrConflict: a version CAS lost; the plain forms retry it.
	ErrConflict = errors.New("execution: version conflict")
	// ErrStartClaimed: a root ID that does not exist is claimed by a
	// committed admission that queued its message instead of starting it,
	// so there is nothing to stop under that ID.
	ErrStartClaimed = errors.New("execution: root id claimed without a start")
	// ErrCutOutstanding: Cut on a stream whose previous cut's Tx is still
	// open. The refused Tx reruns once that Tx has ended (Settled).
	ErrCutOutstanding = errors.New("execution: cut outstanding")
)

// Lease and log errors come from the store seam, which satisfies Leases
// directly; these name them for errors.Is in callers.
var (
	ErrLeaseLost   = store.ErrLeaseLost
	ErrLeaseHeld   = store.ErrLeaseHeld
	ErrSeqConflict = store.ErrSeqConflict
)

// Version is the CAS token of an Execution row.
type Version int64

// Hint topics. The data layer publishes them after commit; Tail
// subscribers wake on them.
func ExecTopic(id kernel.ExecID) string   { return "exec/" + string(id) }
func StreamTopic(id kernel.ExecID) string { return "stream/" + string(id) }
