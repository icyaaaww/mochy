// Package worker is the machine work entry: Kinds registers machine.sweep,
// which ends Grace that is over and settles calls past their deadline, and
// JoinSweep queues it. host only collects them.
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

// SweepKind is the periodic machine sweep.
const SweepKind workdomain.KindName = "machine.sweep"

// SweepEvery spaces the sweeps; Grace is judged to this precision, and
// reads judge it exactly in between.
const SweepEvery = 10 * time.Second

// sweepKey is the one item every process joins.
const sweepKey = "machine.sweep"

var sweepSpec = workdomain.KindSpec{MaxAttempts: 3, Timeout: time.Minute, Retention: time.Minute,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: 10 * time.Second}}

// Kinds is machine's work registration: machine.sweep running sweep
// (machine/app's Service.Sweep). A failed sweep is only logged; the next
// one runs SweepEvery on, so the item never ends.
func Kinds(sweep func(context.Context) error, clock kernel.Clock) []workapp.KindReg {
	return []workapp.KindReg{{Name: SweepKind, Spec: sweepSpec, MaxConcurrent: 1,
		Handler: workapp.HandlerFunc(func(ctx context.Context, _ workapp.AttemptInput) workdomain.Outcome {
			if err := sweep(ctx); err != nil && ctx.Err() == nil {
				slog.WarnContext(ctx, "machine: sweep failed; retrying at the next one", "err", err)
			}
			next := clock.Now().Add(SweepEvery)
			return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
		})}}
}

// Enqueuer is the work.Queue command JoinSweep calls.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error)
}

// JoinSweep queues machine.sweep in tx, due now, keeping the one already
// queued; a process serving user machines calls it at boot.
func JoinSweep(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: SweepKind, Key: sweepKey, Payload: []byte(sweepKey)})
	return err
}
