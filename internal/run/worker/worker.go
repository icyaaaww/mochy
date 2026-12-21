// Package worker is the job entry of run: the handlers of run.attempt, its
// give-up path, run.wake and tools.await, and Kinds,
// run's full work registration with the give-up Terminal hook, which host
// only collects. The kind names and payloads are app's (tools.await's are
// tools/app's): run's own Txs enqueue those items.
package worker

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Attempts is what the run.attempt handlers call; *app.Attempts has it.
type Attempts interface {
	RunAttempt(ctx context.Context, a app.Attempt) (app.AttemptResult, error)
	FailAbandonedRunIn(ctx context.Context, s app.EndScope, g app.GiveUp) error
}

// Wakes is what the run.wake handler calls; *app.Wakes has it.
type Wakes interface {
	WakeOnFacts(ctx context.Context, j app.WakeJob, item string) error
}

// Claim is one claimed run.attempt item: its payload, the WriterKey lease
// and the item's wait generation. A stop is on the root execution row,
// which the attempt reads (D-r4-2).
type Claim struct {
	Payload []byte
	Lease   kernel.LeaseRef
	WaitGen int64
}

// AttemptHandler runs one claim of a run.attempt item.
func AttemptHandler(a Attempts) func(context.Context, Claim) (app.AttemptResult, error) {
	return func(ctx context.Context, c Claim) (app.AttemptResult, error) {
		p, err := app.DecodeAttempt(c.Payload)
		if err != nil {
			return app.AttemptResult{}, err
		}
		if p.Run != "" {
			ctx = obs.WithRun(ctx, string(p.Run))
		}
		return a.RunAttempt(ctx, app.Attempt{Run: p.Run, Owner: p.Owner, Exec: p.Exec, Lease: c.Lease, WaitGen: c.WaitGen})
	}
}

// GiveUpHandler ends the run of a run.attempt item whose retry budget ran
// out, under the lease work reacquired for it, through the caller's scope s.
func GiveUpHandler(a Attempts) func(ctx context.Context, payload []byte, lease kernel.LeaseRef, s app.EndScope) error {
	return func(ctx context.Context, payload []byte, lease kernel.LeaseRef, s app.EndScope) error {
		return giveUp(ctx, a, payload, app.GiveUp{Lease: lease}, s)
	}
}

// GiveUpTerminal is the run.attempt Terminal hook: it ends the run of a
// Dead or Cancelled item failed (timed out when its last attempt ran out
// of time, stopped when its root is stopping) in work's Tx, under the
// lease work holds there, reading through scope(tx).
func GiveUpTerminal(a Attempts, scope func(store.Tx) app.EndScope) func(ctx context.Context, tx store.Tx, it workdomain.Item, ev workdomain.ItemTerminated, lease kernel.LeaseRef) error {
	return func(ctx context.Context, tx store.Tx, it workdomain.Item, ev workdomain.ItemTerminated, lease kernel.LeaseRef) error {
		return giveUp(ctx, a, it.Payload(), app.GiveUp{Lease: lease, TimedOut: ev.TimedOut}, scope(tx))
	}
}

// giveUp is g for the run payload names.
func giveUp(ctx context.Context, a Attempts, payload []byte, g app.GiveUp, s app.EndScope) error {
	p, err := app.DecodeAttempt(payload)
	if err != nil {
		return err
	}
	g.Run = p.Run
	return a.FailAbandonedRunIn(ctx, s, g)
}
