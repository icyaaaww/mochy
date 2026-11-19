package worker

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/app"
	"github.com/mochyai/mochy/internal/work/domain"
)

// purgeSpec is the old purgePolicy.
var purgeSpec = domain.KindSpec{MaxAttempts: 5, Timeout: 30 * time.Second, Retention: time.Hour,
	Backoff: domain.BackoffPolicy{Base: time.Second, Cap: time.Minute}}

// PurgeEvery is work.purge's spacing, the old worker's purge sweep.
const PurgeEvery = 45 * time.Second

// purgeBatch bounds one work.purge round, the old core's Batch.
const purgeBatch = 64

// purgeKey is work.purge's fixed dedupe key: every process joins the one
// item, which reschedules itself.
const purgeKey = "work.purge"

// Kinds is work's own registration: work.purge on items, clearing the
// retained items of the kinds in reg.
func Kinds(items app.Items, reg *app.Registry, clock kernel.Clock) []app.KindReg {
	purge := app.Purge{Items: items, Kinds: reg, Clock: clock, Interval: PurgeEvery, Limit: purgeBatch}
	return []app.KindReg{{Name: app.PurgeKind, Spec: purgeSpec, MaxConcurrent: 1, Handler: purge}}
}

// Enqueuer is the Queue command JoinPurge calls, narrowed for this
// package's fake.
type Enqueuer interface {
	EnqueueTx(ctx context.Context, tx store.Tx, req app.EnqueueReq) (domain.ItemID, bool, error)
}

// JoinPurge queues work.purge in tx, keeping the one already queued; a
// process calls it at boot.
func JoinPurge(ctx context.Context, tx store.Tx, w Enqueuer) error {
	_, _, err := w.EnqueueTx(ctx, tx, app.EnqueueReq{Kind: app.PurgeKind, Key: purgeKey, Payload: []byte(purgeKey)})
	return err
}
