package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// Purge bounds and ages (old execution_commit.go purgeKind): one round
// clears up to PurgeBatch executions' logs and as many early stops. A stop
// is kept StopTTL, past any retry of the run POST it got ahead of.
const (
	PurgeBatch = 1000
	StopTTL    = time.Hour
)

// Purged is what one PurgeEnded round deleted.
type Purged struct {
	Streams int
	Stops   int
}

// PurgeEnded is one link of the execution.purge chain: it drops the stream
// and pending log of every execution that ended more than StreamTTL before
// now (Delivered counts as ended), and the early stops older than StopTTL,
// at most limit of each, in one Tx. The execution rows stay, so ReadResult
// and GetStatus still answer; Follow then finds no stream (ErrNotFound).
func (s *Service) PurgeEnded(ctx context.Context, now time.Time, limit int) (p Purged, err error) {
	err = s.do(ctx, func(u Unit) error {
		var err error
		if p.Streams, err = u.Purges().PurgeStreams(ctx, now.Add(-domain.StreamTTL), limit); err != nil {
			return err
		}
		p.Stops, err = u.Purges().PurgeStops(ctx, StopTTL, limit)
		return err
	})
	return p, err
}

// PurgeBranchesIn drops, in u's Tx, the executions of branches whose
// conversation rows the deleted-branch purge dropped: their runs, their
// tools' and delegates' executions, streams and early stops. It returns
// how many executions went.
func (s *Service) PurgeBranchesIn(ctx context.Context, u Unit, bs []kernel.BranchID) (int, error) {
	if len(bs) == 0 {
		return 0, nil
	}
	return u.Purges().PurgeBranches(ctx, bs)
}
