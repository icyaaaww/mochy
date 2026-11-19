// Package worker is execution's work registration, which host only
// collects: the kind execution.purge, the purge
// chain that keeps the links going, and execution's attempt-end hook.
package worker

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/job"
	"github.com/mochyai/mochy/internal/kernel"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// purgeSpec is the old purgePolicy. A link keeps its minute key after it
// ends, so a process joining late meets the chain's own link.
var purgeSpec = workdomain.KindSpec{MaxAttempts: 5, Timeout: 30 * time.Second, Retention: time.Hour, KeepKey: true,
	Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// Kinds is execution's work registration: the purge on p, *app.Service
// in production; clock dates the purges.
func Kinds(p job.Purger, clock kernel.Clock) []workapp.KindReg {
	return []workapp.KindReg{
		{Name: job.PurgeKind, Spec: purgeSpec, MaxConcurrent: 1, Handler: handler(job.Purge(p, clock))},
	}
}

// handler runs h on the item's payload. A store error retries with
// backoff; only a payload that does not decode is final.
func handler(h func(context.Context, []byte) error) workapp.Handler {
	return workapp.HandlerFunc(func(ctx context.Context, in workapp.AttemptInput) workdomain.Outcome {
		if err := h(ctx, in.Payload); err != nil {
			return workapp.Fail(err, func(err error) bool { return errors.Is(err, app.ErrBadPayload) })
		}
		return workdomain.Outcome{Kind: workdomain.OutcomeSucceeded}
	})
}
