package worker

import (
	"context"
	"errors"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
	"log/slog"
	"math"
	"time"
)

// attemptSpec is the old agentRunPolicy: no overall timeout and three
// lease expiries.
var attemptSpec = workdomain.KindSpec{MaxAttempts: 3,
	Backoff:  workdomain.BackoffPolicy{Base: time.Second, Cap: 10 * time.Second},
	FenceKey: func(_ workdomain.ItemID, p []byte) string { return app.AttemptFenceKey(p) }}

// wakeSpec is the old inbox wake: a pending item on an idle branch is
// picked again every 30s until a run answers it (910e189
// internal/service/inbox.go:282-310, internal/data/inbox_repo.go:247).
// MaxAttempts only keeps the failure count from wrapping.
var wakeSpec = workdomain.KindSpec{MaxAttempts: math.MaxInt32, Timeout: 30 * time.Second, Retention: time.Hour,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: 30 * time.Second}}

// Kinds is run's work registration: run.attempt on a, run.wake on w and
// tools.await and tools.await_local on aw, whose call tools
// continues and whose end run commits; clock dates the rerun of a call
// whose world is offline. run.attempt retries a lease expiry and a
// database failure (storeFault) and no other error. run.attempt is unbounded, as the old worker ran
// agent runs: a parent and its sub-agents share the kind, so a bound lets
// held children keep their parent's deadline from being claimed.
func Kinds(a Attempts, w Wakes, aw Awaits, clock kernel.Clock) []workapp.KindReg {
	attempt, wake := AttemptHandler(a), WakeHandler(w)
	return []workapp.KindReg{
		{Name: app.KindAttempt, Spec: attemptSpec, MaxConcurrent: workapp.Unbounded,
			TraceParent: app.AttemptTraceParent,
			Handler: workapp.HandlerFunc(func(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
				r, err := attempt(ctx, Claim{Payload: in.Payload, Lease: in.Lease})
				if err != nil {
					return failLogged(ctx, in, err, func(err error) bool { return !storeFault(ctx, err) }, "run", runOf(in.Payload))
				}
				return attemptOutcome(r)
			})},
		{Name: app.KindWake, Spec: wakeSpec, MaxConcurrent: 16,
			Handler: workapp.HandlerFunc(func(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
				if err := wake(ctx, string(in.ItemID), in.Payload); err != nil {
					return workapp.Fail(err, badPayload)
				}
				return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
			})},
		awaitKind(aw, clock),
		awaitLocalKind(aw, clock),
	}
}

func badPayload(err error) bool { return errors.Is(err, app.ErrBadPayload) }

// failLogged is workapp.Fail(err, final), with the error logged when the
// attempt fails: work keeps only the outcome, so a final error would
// otherwise leave nothing but the give-up's generic text (a run's
// internal failure, a call's interruption). A final error logs as an
// error, a retryable one as a warning; a yield is no failure and logs
// nothing. attrs name what the item drives.
func failLogged(ctx context.Context, in workapp.AttemptInput, err error, final func(error) bool, attrs ...any) workdomain.Outcome {
	out := workapp.Fail(err, final)
	if out.Kind != workdomain.OutcomeFailed {
		return out
	}
	level := slog.LevelError
	if out.Retryable {
		level = slog.LevelWarn
	}
	args := append([]any{"kind", in.Kind, "item", in.ItemID, "no", in.No, "retryable", out.Retryable}, attrs...)
	slog.Log(ctx, level, "run: attempt failed", append(args, "err", err)...)
	return out
}

// runOf is the run a run.attempt payload names, "" for one that does not
// decode: the error being logged then says why.
func runOf(payload []byte) string {
	p, err := app.DecodeAttempt(payload)
	if err != nil {
		return ""
	}
	return string(p.Run)
}

// storeFault reports a database failure the attempt did not cause: a Tx
// that failed uncommitted past InTx's redo budget, a commit whose outcome
// is unknown, or a Tx that ran past MaxTxDuration while the attempt's own
// ctx lived. It spends one retry, as a lease expiry does, and the next
// attempt rebuilds from what was committed; every other error is final.
func storeFault(ctx context.Context, err error) bool {
	return errors.Is(err, store.ErrRetryable) || errors.Is(err, store.ErrCommitUnknown) ||
		errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// attemptOutcome maps run's attempt result to work's outcome; a Wait with
// a foreground deadline reruns at it (Classify). A lost lease
// ends as Yielded: work's End then fails on the fence and the new holder's
// attempt stands.
func attemptOutcome(r app.AttemptResult) workdomain.Outcome {
	switch r.Kind {
	case app.ResultDone:
		return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded, Recorded: r.Ended}
	case app.ResultWait:
		o := workdomain.Outcome{Kind: workdomain.OutcomeParked}
		if !r.Next.IsZero() {
			o.Next = &r.Next
		}
		return o
	}
	return workdomain.Outcome{Kind: workdomain.OutcomeYielded}
}
