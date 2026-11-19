// Package inject lets other contexts add nodes to an agent attempt without
// run's loop importing them: a contributor implements Contributor and the
// host registers it with the loop. Every edge points down to this L0
// package, whatever the contributor's layer: the todo reminder (tools,
// below run) contributes nodes; memory (above run) gives instructions. The
// package is owned by run.
package inject

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// Req is the attempt a contribution is asked for. FirstOfRun is true only
// for the first attempt of a run. Tools names the tools the run's frozen
// selection shows the model.
type Req struct {
	Owner      kernel.OwnerID
	Tree       kernel.TreeID
	Branch     kernel.BranchID
	Run        kernel.RunID
	RunExec    kernel.ExecID
	FirstOfRun bool
	Tools      []string
	// Nodes is the attempt's committed path, oldest first, as the loop
	// read and folded it; a contributor that folds history reads this
	// instead of the store again.
	Nodes []wire.Node
}

// Contributor returns the nodes to inject before the attempt's first model
// call, or none, as history stores them. It is read-only: the loop
// appends and records the nodes under its own fence, giving each its id
// when it has none and the run as its Origin. An error does not fail the attempt: the loop logs
// it and proceeds without that contributor's nodes.
type Contributor interface {
	Contribute(ctx context.Context, r Req) ([]wire.Node, error)
}

// Instructor returns system instructions for every model request of an
// attempt, after the run's own instructions and before its history. They
// are never written to history, so an Instructor gives every attempt of a
// run the same text: it keeps its own idempotent record of what it decided
// for the run. An error does not fail the attempt: the loop logs it and
// sends the attempt without that instructor's text.
type Instructor interface {
	Instructions(ctx context.Context, r Req) ([]string, error)
}
