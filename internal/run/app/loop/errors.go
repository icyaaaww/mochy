// Package loop drives one agent attempt of a run on the eino ADK
// ChatModelAgent (D-r4-17): the loop handler holds the round barrier,
// parking and commits in the hooks of a fresh agent, and every fact goes
// through the attempt's own writes (Writes) under its fence. The ports
// it reads other contexts through are declared here.
package loop

import (
	"errors"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

var (
	// ErrYield is the cancel cause of a Drive ctx when the process is
	// draining; a stop is execdomain.ErrStopped (D-r4-2).
	ErrYield = errors.New("loop: yield to another process")
	// ErrPark ends the agent at a boundary where every open call is parked.
	ErrPark = errors.New("loop: parked")

	// The writes' and ToolExecs' errors, wrapping the store's so errors.Is
	// works on both.
	ErrFenced        = errors.New("loop: fenced")
	ErrSeqConflict   = errors.New("loop: seq conflict")
	ErrInputsChanged = errors.New("loop: inputs changed")
	ErrLeaseHeld     = errors.New("loop: exec lease held")
	// ErrBranchDeleted is wire.ErrBranchDeleted: the branch was deleted
	// under the attempt, which then ends cancelled (D-convapp-17).
	ErrBranchDeleted = wire.ErrBranchDeleted
)

// ModelFailure is the classification a model error carries when the
// model context gave up on it.
type ModelFailure interface {
	error
	FailureKind() runevent.FailureKind
	Retryable() bool
}

// errFinished ends the agent at a boundary that finished the turn.
var errFinished = errors.New("loop: turn finished")

// errToolsChanged ends the active agent runner so Drive rebuilds it directly
// with the already-compiled nextPlan whose tool declarations changed.
var errToolsChanged = errors.New("loop: compiled tool set changed")

// errCompactNeeded ends the active agent runner so Drive returns to the outer
// boundary loop to compact the path.
var errCompactNeeded = errors.New("loop: compaction needed")
