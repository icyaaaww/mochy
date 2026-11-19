// Package domain holds the rules of execution: the Execution aggregate and
// its state machine, delivery modes and routes, lineage, the Stream log with
// its gen and round rules, and EarlyStop. Every command is a pure
// function of its arguments; time comes in as a parameter. Chunk payloads
// are opaque here.
package domain

import "errors"

var (
	// ErrInvalidExecution: a Start argument or a snapshot is malformed.
	ErrInvalidExecution = errors.New("execution: invalid execution")
	// ErrParentEnded: the parent execution has already ended.
	ErrParentEnded = errors.New("execution: parent ended")
	// ErrPlacementMismatch: Owner or RootRun differ from the parent, or an
	// EarlyStop belongs to another owner.
	ErrPlacementMismatch = errors.New("execution: placement mismatch")
	// ErrAlreadyEnded: the execution has ended.
	ErrAlreadyEnded = errors.New("execution: already ended")
	// ErrCancelRequested: the execution is being cancelled.
	ErrCancelRequested = errors.New("execution: cancel requested")
	// ErrDeliveryIrreversible: background never turns back to foreground.
	ErrDeliveryIrreversible = errors.New("execution: delivery irreversible")
	// ErrWorkItemRequired: background, run and delegation need a work item.
	ErrWorkItemRequired = errors.New("execution: work item required")
	// ErrWorkItemBound: a different work item is already bound.
	ErrWorkItemBound = errors.New("execution: work item already bound")
	// ErrFenceKeyInvalid: an execution without a work item must use
	// kernel.ExecFenceKey(id).
	ErrFenceKeyInvalid = errors.New("execution: invalid fence key")
	// ErrFenceMismatch: the lease key is not the execution's FenceKey.
	ErrFenceMismatch = errors.New("execution: fence key mismatch")
	// ErrStaleGen: the lease gen is not the stream's current gen (a zombie
	// writer), or a new gen does not move past it.
	ErrStaleGen = errors.New("execution: stale gen")
	// ErrNoGenStart: the lease gen has no GenStart in the stream yet.
	ErrNoGenStart = errors.New("execution: no GenStart for gen")
	// ErrStreamSealed: the stream is sealed.
	ErrStreamSealed = errors.New("execution: stream sealed")
	// ErrRoundRegress: a round moves below the stream's current round.
	ErrRoundRegress = errors.New("execution: round regress")
	// ErrNotEnded: delivery is claimed before the execution ended.
	ErrNotEnded = errors.New("execution: not ended")
	// ErrAlreadyDelivered: the result was delivered already.
	ErrAlreadyDelivered = errors.New("execution: already delivered")
	// ErrRouteMismatch: the claimed route is not DeliveryRoute(e, parent).
	ErrRouteMismatch = errors.New("execution: route mismatch")
	// ErrInvalidCursor: the cursor does not name a chunk of this stream.
	ErrInvalidCursor = errors.New("execution: invalid cursor")
	// ErrInvalidOutcome: the outcome status is unknown.
	ErrInvalidOutcome = errors.New("execution: invalid outcome")
)
