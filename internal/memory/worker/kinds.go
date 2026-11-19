// Package worker is memory's work entry: Kinds, the registration of the
// four pipeline kinds with their policies, which host only collects. Every
// lease is work's; a holder that vanished is taken over within it, and
// only work retries.
package worker

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// MaxAttempts is work's retry budget: each spec allows one attempt more.
// week is how long an ended item is kept for inspection.
const week = 7 * 24 * time.Hour

var (
	// generateSpec: one run's end, failing only when its admission does,
	// which a short backoff retries.
	generateSpec = workdomain.KindSpec{MaxAttempts: 2, Timeout: 2 * time.Minute, Retention: week,
		Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}
	// stage1Spec: one extraction call, three attempts in all as upstream's
	// retry_remaining, retried over half an hour of provider outage before
	// the watermark is given up; the timeout keeps a stuck call from
	// holding a slot of the running cap.
	stage1Spec = workdomain.KindSpec{MaxAttempts: 2, Timeout: 10 * time.Minute, Retention: week,
		Backoff: workdomain.BackoffPolicy{Base: 5 * time.Minute, Cap: time.Hour}}
	// consolidateSpec: upstream's phase-2 lease as the timeout, so a stuck
	// agent cannot hold the lane, and a reset off it, forever.
	consolidateSpec = workdomain.KindSpec{MaxAttempts: 2, Timeout: time.Hour, Retention: week,
		Backoff: workdomain.BackoffPolicy{Base: 5 * time.Minute, Cap: time.Hour}}
	// resetSpec: a reset the user asked for must complete.
	resetSpec = workdomain.KindSpec{MaxAttempts: 3, Timeout: 10 * time.Minute, Retention: week,
		Backoff: workdomain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}
)

// Kinds is memory's work registration on svc.
func Kinds(svc *app.Service) []workapp.KindReg {
	return []workapp.KindReg{
		{Name: app.KindGenerate, Spec: generateSpec, MaxConcurrent: workapp.Unbounded, Handler: workapp.HandlerFunc(svc.Generate)},
		{Name: app.KindStage1, Spec: stage1Spec, MaxConcurrent: workapp.Unbounded, Handler: workapp.HandlerFunc(svc.Stage1)},
		{Name: app.KindConsolidate, Spec: consolidateSpec, MaxConcurrent: workapp.Unbounded, Handler: workapp.HandlerFunc(svc.Consolidate)},
		{Name: app.KindReset, Spec: resetSpec, MaxConcurrent: workapp.Unbounded, Handler: workapp.HandlerFunc(svc.ResetItem)},
	}
}

// Terminal is what an item of a memory kind does in the Tx that moves it
// to Dead or Cancelled: a stage-1 job records its watermark, a
// consolidation paces the next, a reset clears the state. Host registers
// each as the kind's work Terminal hook.
func Terminal(svc *app.Service) map[workdomain.KindName]func(context.Context, store.Tx, workdomain.Item, workdomain.ItemTerminated, kernel.LeaseRef) error {
	return map[workdomain.KindName]func(context.Context, store.Tx, workdomain.Item, workdomain.ItemTerminated, kernel.LeaseRef) error{
		app.KindStage1: func(ctx context.Context, tx store.Tx, it workdomain.Item, _ workdomain.ItemTerminated, _ kernel.LeaseRef) error {
			return svc.Stage1Ended(ctx, tx, it.ID(), it.Payload())
		},
		app.KindConsolidate: func(ctx context.Context, tx store.Tx, it workdomain.Item, _ workdomain.ItemTerminated, _ kernel.LeaseRef) error {
			return svc.ConsolidateEnded(ctx, tx, it.Payload())
		},
		app.KindReset: func(ctx context.Context, tx store.Tx, it workdomain.Item, _ workdomain.ItemTerminated, _ kernel.LeaseRef) error {
			return svc.ResetEnded(ctx, tx, it.Payload())
		},
	}
}
