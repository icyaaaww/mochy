package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// Queue is work's commands for the contexts that queue and wake items: each
// runs in the caller's Tx, so the item commits with the caller's own
// writes. A zero time means now; a ref names an item by ID or by
// {Kind, Key}, which is the live item under that key.
type Queue struct {
	items   Items
	clock   kernel.Clock
	metrics *obs.Metrics
}

func NewQueue(items Items, clock kernel.Clock) *Queue {
	return &Queue{items: items, clock: clock}
}

// SetMetrics attaches a process-wide metrics registry to record enqueued work
// items after their enclosing transaction commits.
func (q *Queue) SetMetrics(m *obs.Metrics) {
	if q != nil {
		q.metrics = m
	}
}

// EnqueueTx creates an item, or returns the item already holding
// {Kind, Key} (created false), woken to req.Due while live. A payload over
// domain.MaxPayload is ErrPayloadTooLarge; under a KindSpec.KeepKey kind
// an ended item holds the key until purged and another payload is
// domain.ErrConflict.
func (q *Queue) EnqueueTx(ctx context.Context, tx store.Tx, req EnqueueReq) (domain.ItemID, bool, error) {
	now := q.clock.Now()
	if req.Due.IsZero() {
		req.Due = now
	}
	id, created, err := q.items.EnqueueTx(ctx, tx, req, NewItemID(), now)
	if err == nil && created && q.metrics != nil && tx != nil {
		kind := string(req.Kind)
		m := q.metrics
		tx.OnCommit(func() { m.IncWorkEnqueued(kind) })
	}
	return id, created, err
}

// WakeTx moves the item's Due or RerunAt earlier.
func (q *Queue) WakeTx(ctx context.Context, tx store.Tx, ref ItemRef, at time.Time) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	now := q.clock.Now()
	return q.items.WakeTx(ctx, tx, ref, orNow(at, now), now)
}

// RescheduleTx sets the item's Due or RerunAt exactly.
func (q *Queue) RescheduleTx(ctx context.Context, tx store.Tx, ref ItemRef, at time.Time) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	now := q.clock.Now()
	return q.items.RescheduleTx(ctx, tx, ref, orNow(at, now), now)
}

// VoidTx ends a never-started Scheduled item; any other live item is
// domain.ErrNotVoidable and keeps its state, so the caller wakes it
// instead; a terminal one is domain.ErrTerminal, and ErrNotFound when
// {Kind, Key} has no live item.
func (q *Queue) VoidTx(ctx context.Context, tx store.Tx, ref ItemRef) error {
	if err := ref.Validate(); err != nil {
		return err
	}
	return q.items.VoidTx(ctx, tx, ref, q.clock.Now())
}

// LiveTx reads the live items of kind whose dedupe key starts with
// prefix, oldest first. It takes no lock: a claim or end committed after
// the caller's snapshot is not seen.
func (q *Queue) LiveTx(ctx context.Context, tx store.Tx, kind domain.KindName, prefix string) ([]LiveItem, error) {
	return q.items.LiveTx(ctx, tx, kind, prefix)
}

// LiveAt reads the live items of kind whose dedupe key starts with prefix on a
// read-only store.Snapshot.
func (q *Queue) LiveAt(ctx context.Context, sn store.Snapshot, kind domain.KindName, prefix string) ([]LiveItem, error) {
	return q.items.LiveAt(ctx, sn, kind, prefix)
}

// LockLiveItemTx locks and reads the live work_items row id inside the caller's
// Tx so concurrent claim/void/end transitions serialize against the caller.
func (q *Queue) LockLiveItemTx(ctx context.Context, tx store.Tx, id domain.ItemID) (LiveItem, bool, error) {
	return q.items.LockLiveItemTx(ctx, tx, id)
}

// EndTx ends the attempt Running under lease with out and lets lease go.
// An owner whose business commit is its attempt's end calls it there, so
// no reader sees the business end while the key is still held; the
// attempt's own End later is superseded.
func (q *Queue) EndTx(ctx context.Context, tx store.Tx, lease kernel.LeaseRef, out domain.Outcome) error {
	return q.items.EndTx(ctx, tx, lease, out, q.clock.Now())
}

// ProgressTx records, in the caller's Tx, that the attempt Running under
// lease committed progress of its own: the item's failures count from
// zero, so the interruptions of a long attempt that keeps committing do
// not add up to Dead. The item's own End still classifies the attempt.
func (q *Queue) ProgressTx(ctx context.Context, tx store.Tx, lease kernel.LeaseRef) error {
	return q.items.ProgressTx(ctx, tx, lease)
}

// orNow is at, or now when at is zero: a zero wake on a Running item would
// otherwise clear its RerunAt and drop the wake.
func orNow(at, now time.Time) time.Time {
	if at.IsZero() {
		return now
	}
	return at
}
