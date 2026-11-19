package kit

import (
	"context"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Runs reads runs with the admit key the old protocol names them by;
// run/app.Runs has it. Get returns run/domain.ErrRunNotFound;
// Active and Last return nil when there is none. The caller checks the
// owner of what Get, Active and Last return: an id is not a capability.
type Runs interface {
	Get(ctx context.Context, id kernel.RunID) (rundomain.Record, error)
	Active(ctx context.Context, b kernel.BranchID) (*rundomain.Record, error)
	Last(ctx context.Context, b kernel.BranchID) (*rundomain.Record, error)
	ListActive(ctx context.Context, o kernel.OwnerID) ([]rundomain.Record, error)
}

// Streams reads the folded head of an execution's stream for its owner
// (execution/app.ErrNotFound for anyone else). The old resume protocol
// numbers its cursors against it: liveOffset, the round mark and whether a
// cursor's chunk still exists.
type Streams interface {
	Head(ctx context.Context, p kernel.Principal, id kernel.ExecID) (execdomain.StreamHead, error)
}
