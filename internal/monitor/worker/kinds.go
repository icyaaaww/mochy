// Package worker registers the monitor's work: monitor.fire, one tick of a
// clock monitor, and monitor.stream, one attempt following a stream
// monitor, with their Terminal hook; monitor.purge, which deletes the
// ended monitors nothing reads any more, and JoinPurge, which queues it.
package worker

import (
	"context"
	"log/slog"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// fireSpec is monitor.fire's policy. Every committed tick resets the
// failure count, and MaxAttempts is a retry budget: one tick's item goes
// Dead on its 21st failed attempt in a row, at the backoff below over an
// hour of steady failure. Timeout covers the check's own minute,
// its kill and the minute around it. The item's default lease is its
// fence; work.purge reclaims it.
var fireSpec = workdomain.KindSpec{MaxAttempts: 20, Retention: time.Hour,
	Timeout: domain.CheckTimeout + domain.KillGrace + time.Minute,
	Backoff: workdomain.BackoffPolicy{Base: 5 * time.Second, Cap: 5 * time.Minute}}

// fireConcurrency is how many ticks one process runs at once.
const fireConcurrency = 8

// streamSpec is monitor.stream's: fireSpec's retry budget and backoff,
// with no timeout, since an attempt follows its stream for up to
// domain.StreamAttempt and ends then, which also resets the failure count.
// Every stream runs at once: each waits on its command's output.
var streamSpec = workdomain.KindSpec{MaxAttempts: fireSpec.MaxAttempts, Retention: fireSpec.Retention,
	Backoff: fireSpec.Backoff}

// PurgeKind deletes the monitors that ended over a day ago, then schedules
// itself again.
const PurgeKind workdomain.KindName = "monitor.purge"

// PurgeEvery is the spacing of the purges; a row an hour past its day is
// nothing.
const PurgeEvery = time.Hour

// purgeKey is monitor.purge's fixed dedupe key: every process joins the one
// item, which reschedules itself.
const purgeKey = "monitor.purge"

// purgeSpec gives a purge with a backlog time to work through it, one
// bounded Tx at a time.
var purgeSpec = workdomain.KindSpec{MaxAttempts: 3, Timeout: 10 * time.Minute, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// Monitors is what the monitor's kinds run; monitor/app's Service is one.
type Monitors interface {
	Fire(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome
	Stream(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome
	Terminated(ctx context.Context, tx store.Tx, id domain.ID, dead bool) error
	Purge(ctx context.Context) error
}

// Kinds is the monitor's work registration: monitor.fire, monitor.stream
// and monitor.purge on m. A failed purge is retried at the next one, an hour
// on: the item never ends, so the purges never stop.
func Kinds(m Monitors, clock kernel.Clock) []workapp.KindReg {
	return []workapp.KindReg{
		{Name: domain.KindFire, Spec: fireSpec, MaxConcurrent: fireConcurrency, Handler: workapp.HandlerFunc(m.Fire)},
		{Name: domain.KindStream, Spec: streamSpec, MaxConcurrent: workapp.Unbounded, Handler: workapp.HandlerFunc(m.Stream)},
		{Name: PurgeKind, Spec: purgeSpec, MaxConcurrent: 1,
			Handler: workapp.HandlerFunc(func(ctx context.Context, _ workapp.AttemptInput) workdomain.Outcome {
				if err := m.Purge(ctx); err != nil && ctx.Err() == nil {
					slog.WarnContext(ctx, "monitor: purge of ended monitors failed; retrying next hour", "err", err)
				}
				next := clock.Now().Add(PurgeEvery)
				return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Next: &next}
			})},
	}
}

// Enqueuer is the work.Queue command JoinPurge calls, narrowed for this
// package's fake.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req workapp.EnqueueReq) (workdomain.ItemID, bool, error)
}

// JoinPurge queues monitor.purge in tx, due now, keeping the one already
// queued; a process calls it at boot.
func JoinPurge(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, workapp.EnqueueReq{Kind: PurgeKind, Key: purgeKey, Payload: []byte(purgeKey)})
	return err
}

// Terminal is the monitor's Terminal hooks, one for each source's kind: an
// item that went Dead ends its monitor as failed, and closes it; a stop's
// void, which reaches the hook as Cancelled after the stop ended the
// monitor itself, only closes it.
func Terminal(f Monitors) map[workdomain.KindName]workapp.TerminalHook {
	hook := func(ctx context.Context, tx store.Tx, it workdomain.Item, ev workdomain.ItemTerminated, _ kernel.LeaseRef) error {
		switch ev.State {
		case workdomain.Dead, workdomain.Cancelled:
			return f.Terminated(ctx, tx, domain.ID(it.Payload()), ev.State == workdomain.Dead)
		}
		return nil
	}
	return map[workdomain.KindName]workapp.TerminalHook{domain.KindFire: hook, domain.KindStream: hook}
}
