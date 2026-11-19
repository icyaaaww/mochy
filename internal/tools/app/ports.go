package app

import (
	"context"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"io"

	"github.com/mochyai/mochy/internal/execenv"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/toolrt"
)

// Worlds reopens a world by Ref; its signature is execenv.Provisioner.Open
// verbatim. ErrNotFound is final, ErrUnavailable retryable. Worlds that are
// also an execenv.Deferrer (the registry) keep a stop that cannot reach a
// world now.
type Worlds interface {
	Open(ctx context.Context, ref execenv.Ref) (execenv.World, error)
}

// ExecStreams opens a new attempt generation of a tool exec's stream under
// lease and returns its Emitter. It is idempotent per (exec, gen).
type ExecStreams interface {
	OpenAttempt(ctx context.Context, id kernel.ExecID, lease kernel.LeaseRef) (toolrt.Emitter, error)
}

// ExecStops is execution's stop path as a background call sees it
// (D-r4-2, D-r4-16): Watch derives the call's ctx, run for owner,
// cancelled with the stop cause once exec is stopping; Stopping reads the cause it already has,
// nil when it is not stopping.
type ExecStops interface {
	Watch(ctx context.Context, exec kernel.ExecID, owner kernel.OwnerID) (context.Context, func())
	Stopping(ctx context.Context, exec kernel.ExecID) (stop error, err error)
}

// Sessions are the background tasks of a conversation as write_stdin and
// TaskStop reach them; execution's ToolExecs satisfies it. BeginRead
// marks a read of a session, which its result commits (Outcome.Read);
// StopTask stops a task idempotently and waits a bounded time for its end.
type Sessions interface {
	BeginRead(ctx context.Context, sc execapp.ToolScope, id, reader kernel.ExecID) (execapp.Session, error)
	Running(ctx context.Context, sc execapp.ToolScope, tool string) ([]execapp.Session, error)
	StopTask(ctx context.Context, sc execapp.ToolScope, id kernel.ExecID) (execapp.TaskStopped, error)
}

// Reads say how far the model has read a command exec runs; execution's
// ToolExecs satisfies it. WaitRead first waits out a read in flight;
// ReadOf reports one as busy.
type Reads interface {
	WaitRead(ctx context.Context, exec kernel.ExecID) (execapp.ReadState, error)
	ReadOf(ctx context.Context, exec kernel.ExecID) (execapp.ReadState, bool, error)
}

// Files is the user's cloud space, read-only to tools except for the
// images Read stores. It is checked by owner. PutImage only creates, by
// content: the same bytes give the same key; an object nothing commits a
// reference to is reclaimed by files.
type Files interface {
	Open(ctx context.Context, owner kernel.OwnerID, key string) (io.ReadCloser, filesapp.ObjectMeta, error)
	PutImage(ctx context.Context, owner kernel.OwnerID, mime string, r io.Reader) (string, error)
}

// Compile-time checks that the base functions and the Worlds port keep the
// signatures their consumers and providers use.
var (
	_ Worlds           = execenv.Provisioner(nil)
	_ toolrt.Exec      = (&Catalog{}).Execute
	_ toolrt.AwaitFunc = (&Catalog{}).AwaitCall
)
