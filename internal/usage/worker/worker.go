// Package worker is the usage entry for work's attempt-end hook.
package worker

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/usage/app"
	usagedata "github.com/mochyai/mochy/internal/usage/data"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var markInterrupted = app.NewMarkInterrupted()

// OnAttemptEnd marks the Open records of the abandoned attempt lease as
// Interrupted. It runs inside the attempt-end Tx after gen moved on, on r
// bound to that Tx. It fails only on storage errors.
func OnAttemptEnd(ctx context.Context, r app.Repos, lease kernel.LeaseRef, at time.Time) error {
	return markInterrupted.Do(ctx, r, lease, at)
}

// AttemptEnd is usage's attempt-end hook: OnAttemptEnd of the ended
// attempt's lease (ev.Lease), on the Tx that ends it, at the event's end
// time.
func AttemptEnd(ctx context.Context, tx store.Tx, ev workdomain.AttemptEnded, _ kernel.LeaseRef) error {
	return OnAttemptEnd(ctx, usagedata.Bind(tx), ev.Lease, ev.EndedAt)
}

var _ workapp.AttemptEndHook = AttemptEnd
