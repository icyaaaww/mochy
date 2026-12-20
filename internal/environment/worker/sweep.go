// Package worker registers the environment's background sweep work kind
// (env.sweep): pruning dead process holds, reconciling stuck fences,
// hibernating idle worlds, reclaiming expired isolated worlds, and purging
// expired preview tickets and grants.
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

// SweepKind is the work kind that runs periodic environment lifecycle sweeps.
const SweepKind workdomain.KindName = "env.sweep"

// SweepEvery is the default spacing between environment sweeps.
const SweepEvery = time.Minute

// sweepKey is env.sweep's fixed dedupe key so all processes converge on one
// self-rescheduling work item.
const sweepKey = "env.sweep"

var sweepSpec = workdomain.KindSpec{
	MaxAttempts: 3,
	Timeout:     5 * time.Minute,
	Retention:   time.Hour,
	Backoff:     workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute},
}

// Sweeper runs one environment sweep pass; environment/app's Lifecycle is one.
type Sweeper interface {
	SweepStep(ctx context.Context) error
}

// Kinds returns the environment's work registration using the default
// SweepEvery interval, with optional preSweep gates invoked before SweepStep
// (e.g. retrying startup legacy adoption and monitor world-id backfill). If a
// preSweep gate returns an error, idle-sleep/reclaim is deferred until the next
// tick so un-backfilled stream monitors are never hibernated.
func Kinds(s Sweeper, clock kernel.Clock, preSweep ...func(context.Context) error) []workapp.KindReg {
	return []workapp.KindReg{
		{
			Name:          SweepKind,
			Spec:          sweepSpec,
			MaxConcurrent: 1,
			Handler: workapp.HandlerFunc(func(ctx context.Context, _ workapp.AttemptInput) workdomain.Outcome {
				for _, gate := range preSweep {
					if gate == nil {
						continue
					}
					if err := gate(ctx); err != nil {
						if ctx.Err() == nil {
							slog.WarnContext(ctx, "environment: startup reconciliation pending; deferring sweep", "err", err)
						}
						next := clock.Now().Add(SweepEvery)
						return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
					}
				}
				if err := s.SweepStep(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "environment: sweep pass failed; retrying next tick", "err", err)
				}
				next := clock.Now().Add(SweepEvery)
				return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
			}),
		},
	}
}

// Enqueuer is the work.Queue command JoinSweep calls, narrowed for fakes.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error)
}

// JoinSweep queues env.sweep in tx, due now, keeping any item already queued;
// processes call it at boot inside JoinPurges.
func JoinSweep(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{
		Kind:    SweepKind,
		Key:     sweepKey,
		Payload: []byte(sweepKey),
	})
	return err
}
