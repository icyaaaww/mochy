package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// PurgeKind purges deleted branches past their retention, then
// schedules itself again.
const PurgeKind workdomain.KindName = "conversation.purge"

// PurgeEvery is the spacing of the passes. A branch is due a whole
// retention after its delete, so an hour late is nothing.
const PurgeEvery = time.Hour

// purgeKey is the kind's fixed dedupe key: every process joins the one
// item, which reschedules itself.
const purgeKey = "conversation.purge"

// purgeSpec gives a pass with a backlog time to work through it, one
// bounded Tx at a time.
var purgeSpec = workdomain.KindSpec{MaxAttempts: 3, Timeout: 10 * time.Minute, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// Purges is what the kind runs; app.PurgeDeleted has it.
type Purges interface {
	Pass(ctx context.Context) error
}

// PurgeKinds registers the kind on p. A failed pass is retried at the
// next one, an hour on: the item never ends, so the passes never stop.
func PurgeKinds(p Purges, clock kernel.Clock) []workapp.KindReg {
	return []workapp.KindReg{{Name: PurgeKind, Spec: purgeSpec, MaxConcurrent: 1,
		Handler: workapp.HandlerFunc(func(ctx context.Context, _ workapp.AttemptInput) workdomain.Outcome {
			if err := p.Pass(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "run: purge of deleted branches failed; retrying next hour", "err", err)
			}
			next := clock.Now().Add(PurgeEvery)
			return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
		})}}
}

// Enqueuer is the work.Queue command JoinPurge calls, narrowed for this
// package's fake.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error)
}

// JoinPurge queues the kind in tx, due now, keeping the one already
// queued; a process calls it at boot.
func JoinPurge(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: PurgeKind, Key: purgeKey, Payload: []byte(purgeKey)})
	return err
}
