// Package inject lets other contexts contribute nodes or epoch-pinned context
// fragments to an agent attempt without run's loop importing them: every edge
// points down to this L0 package, whatever the contributor's layer. The todo
// reminder (tools, below run) contributes boundary nodes via Contributor;
// memory (above run) contributes epoch-pinned fragments via
// EpochContributor. The package is owned by run.
package inject

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
)

// Req is the attempt a contribution is asked for. FirstOfRun is true only
// for the first attempt of a run. Mode is the run's wire.ModeAgent or
// wire.ModeChat. Tools names the tools currently active for the run.
type Req struct {
	Owner      kernel.OwnerID
	Tree       kernel.TreeID
	Branch     kernel.BranchID
	Run        kernel.RunID
	RunExec    kernel.ExecID
	FirstOfRun bool
	Mode       string
	Tools      []string
	// Entries is the attempt's committed timeline, oldest first, as the
	// loop read and folded it: nodes and context entries with their refs.
	// A contributor that folds history reads this instead of the store
	// again. SegmentUpTo is the active compaction segment's UpTo ref, zero
	// when uncompacted.
	Entries     []wire.PathEntry
	SegmentUpTo wire.NodeRef
}

// Contributor returns the nodes to append at the boundary before a model call,
// or none, as history stores them. It is read-only: the loop appends and
// records the nodes under its own fence, giving each its id when it has none
// and the run as its Origin. An error does not fail the attempt: the loop logs
// it and proceeds without that contributor's nodes.
type Contributor interface {
	Contribute(ctx context.Context, r Req) ([]wire.Node, error)
}

// EpochReq is the context passed when a new ContextEpoch is opened (on a
// branch's first turn, after compaction, or on a Re-bake).
type EpochReq struct {
	Owner         kernel.OwnerID
	Tree          kernel.TreeID
	Branch        kernel.BranchID
	Run           kernel.RunID
	SourceKind    string
	SourceID      string
	HasCloudSpace bool
	// Tools are the names of the tools the Epoch opens with.
	Tools []string
	// MemorySections are the memory sections the run's agent loads, and
	// MemoryReadOnly says the epoch holds the memory guide for a run that
	// cannot write files: the run's own, or for a chat run, which reads no
	// memory, that of the epoch it continues.
	MemorySections []string
	MemoryReadOnly bool
	// GateVerified is true only when the loop evaluated EpochEnabled in the
	// current round and got (true, nil), so ContributeEpoch can skip re-checking
	// settings without bypassing authorization.
	GateVerified bool
}

// EpochScopeReq identifies the owner and run source checked at a round
// boundary before deciding whether an EpochContributor is active.
type EpochScopeReq struct {
	Owner      kernel.OwnerID
	SourceKind string
	SourceID   string
}

// EpochContributor returns static fragments to pin into a newly opened
// ContextEpoch and reports whether it is currently enabled for an owner and
// run source. When sn is non-nil, EpochEnabled reads inside that shared read
// snapshot without opening a new transaction. The epoch's fragments show in
// its snapshot: the one user-role <system-reminder> at the head of the
// request, after the epoch's frozen prose. ContributeEpoch is invoked only
// when opening an Epoch, never on steady-state or Delta rounds, keeping the
// request prefix stable throughout the Epoch. An error does not fail the
// attempt: the loop logs it and proceeds without that contributor's fragments.
type EpochContributor interface {
	EpochEnabled(ctx context.Context, sn store.Snapshot, r EpochScopeReq) (bool, error)
	ContributeEpoch(ctx context.Context, r EpochReq) ([]string, error)
}
