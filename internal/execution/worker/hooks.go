package worker

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/hook"
	"github.com/mochyai/mochy/internal/execution/job"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// AttemptEnd is execution's attempt-end hook: in the Tx that ends an
// attempt, before the lease is released, it closes the execution of a
// finally ended item that nobody ended, under the lease valid in that Tx
// (on a takeover, the taker's). svc returns the service, which is built
// on the work store the hook is given to.
func AttemptEnd(svc func() *app.Service, st *executiondata.Store) workapp.AttemptEndHook {
	return func(ctx context.Context, tx store.Tx, ev workdomain.AttemptEnded, lease kernel.LeaseRef) error {
		return hook.AttemptEnd(svc(), st)(ctx, tx, app.AttemptEnd{Item: ev.ItemID, Lease: lease,
			Final: ev.NextState.Terminal(), Canceled: ev.NextState == workdomain.Cancelled,
			TimedOut: ev.Outcome.Kind == workdomain.OutcomeTimedOut, Lost: ev.Outcome.Kind == workdomain.OutcomeAbandoned})
	}
}

// JoinPurge queues, in tx, the execution.purge link of the minute holding
// at, due at its start; a process joins the chain at boot with the current
// minute (old execution_repo.go:53-58). The minute is the dedupe key, so a
// link that is already queued is kept.
func JoinPurge(ctx context.Context, tx store.Tx, w *workapp.Queue, at time.Time) error {
	window := job.PurgeWindow(at)
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: job.PurgeKind,
		Key: workdomain.DedupeKey(job.PurgePayload(window)), Payload: job.PurgePayload(window), Due: window})
	return err
}

// PurgeChain is the attempt-end hook that keeps the chain going: a link
// that ends, succeeded or out of retries, queues the link of the minute
// after its end, in the Tx that ends it. work returns work's Queue, built
// on the store this hook is given to.
func PurgeChain(work func() *workapp.Queue) workapp.AttemptEndHook {
	return func(ctx context.Context, tx store.Tx, ev workdomain.AttemptEnded, _ kernel.LeaseRef) error {
		if ev.Kind != job.PurgeKind || !ev.NextState.Terminal() {
			return nil
		}
		return JoinPurge(ctx, tx, work(), ev.EndedAt.Add(job.PurgeEvery))
	}
}
