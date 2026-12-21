package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/store"
)

// SetMetrics attaches a process-wide metrics registry to record store
// operation latency, outcomes, transaction redos, and liveness transitions.
func (d *DB) SetMetrics(m *obs.Metrics) {
	if d != nil {
		d.metrics.Store(m)
	}
}

// SetTracer attaches a process-wide tracer to emit child spans for traced
// store transactions and reads.
func (d *DB) SetTracer(t *obs.Tracer) {
	if d != nil {
		d.tracer.Store(t)
	}
}

func storeOpOutcome(err error, engineErr bool) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "canceled"
	case errors.Is(err, store.ErrVersionConflict),
		errors.Is(err, store.ErrSeqConflict),
		errors.Is(err, store.ErrFenceMismatch),
		errors.Is(err, store.ErrLeaseLost),
		errors.Is(err, store.ErrLeaseHeld):
		return "conflict"
	case !engineErr:
		return "aborted"
	default:
		return "error"
	}
}

func storeSpanErrClass(err error) string {
	switch {
	case errors.Is(err, store.ErrRetryable):
		return "retryable"
	case errors.Is(err, store.ErrCommitUnknown):
		return "commit_unknown"
	default:
		return "sql_error"
	}
}

func finishStoreTxSpan(span *obs.Span, outcome string, redos int64, err error) {
	if span == nil {
		return
	}
	span.SetAttrs(
		obs.String("mochy.store.outcome", outcome),
		obs.Int("mochy.store.redos", redos),
	)
	if outcome == "error" {
		span.Fail(storeSpanErrClass(err))
	}
	span.End(nil)
}

func finishStoreReadSpan(span *obs.Span, outcome string, err error) {
	if span == nil {
		return
	}
	span.SetAttrs(obs.String("mochy.store.outcome", outcome))
	if outcome == "error" {
		span.Fail(storeSpanErrClass(err))
	}
	span.End(nil)
}
