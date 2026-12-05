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
)

// Req is the attempt a contribution is asked for. FirstOfRun is true only
// for the first attempt of a run. Tools names the tools currently active for
// the run.
type Req struct {
	Owner      kernel.OwnerID
	Tree       kernel.TreeID
	Branch     kernel.BranchID
	Run        kernel.RunID
	RunExec    kernel.ExecID
	FirstOfRun bool
	Tools      []string
	// Entries is the attempt's committed timeline, oldest first, as the
	// loop read and folded it: nodes and context entries with their refs.
	// A contributor that folds history reads this instead of the store
	// again.
	Entries []wire.PathEntry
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
	HasCloudSpace bool
	// Tools are the names of the tools the Epoch opens with.
	Tools []string
}

// EpochContributor returns static fragments to pin into a newly opened
// ContextEpoch. The epoch's fragments show in its snapshot: the one
// user-role <system-reminder> at the head of the request, after the
// epoch's frozen prose. Contributors are invoked only when opening an
// Epoch, never on steady-state or Delta rounds, keeping the request prefix
// stable throughout the Epoch. An error does not fail the attempt: the loop
// logs it and proceeds without that contributor's fragments.
type EpochContributor interface {
	ContributeEpoch(ctx context.Context, r EpochReq) ([]string, error)
}
