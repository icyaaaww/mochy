// Package worker is the capture work entry: Kinds, the registration of
// capture.sweep, which host only collects, and JoinSweep, which queues it.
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

// SweepKind deletes expired recordings, then schedules itself again.
const SweepKind workdomain.KindName = "capture.sweep"

// SweepEvery is the spacing of the sweeps, the old hourly retention pass.
const SweepEvery = time.Hour

// sweepKey is capture.sweep's fixed dedupe key: every process joins the one
// item, which reschedules itself.
const sweepKey = "capture.sweep"

// sweepSpec gives a sweep over many days time to list and delete them.
var sweepSpec = workdomain.KindSpec{MaxAttempts: 3, Timeout: 10 * time.Minute, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// Sweeps is what capture.sweep runs; app.Retention has it.
type Sweeps interface {
	Sweep(ctx context.Context) error
}

// Kinds is capture's work registration: capture.sweep on s. A failed sweep
// is retried at the next one, an hour on, as the old retention loop did:
// the item never ends, so the sweeps never stop.
func Kinds(s Sweeps, clock kernel.Clock) []workapp.KindReg {
	return []workapp.KindReg{{Name: SweepKind, Spec: sweepSpec, MaxConcurrent: 1,
		Handler: workapp.HandlerFunc(func(ctx context.Context, _ workapp.AttemptInput) workdomain.Outcome {
			if err := s.Sweep(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "capture: retention sweep failed; retrying next hour", "err", err)
			}
			next := clock.Now().Add(SweepEvery)
			return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
		})}}
}

// Enqueuer is the work.Queue command JoinSweep calls, narrowed for this
// package's fake.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error)
}

// JoinSweep queues capture.sweep in tx, due now, keeping the one already
// queued; a process calls it at boot.
func JoinSweep(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: SweepKind, Key: sweepKey, Payload: []byte(sweepKey)})
	return err
}
