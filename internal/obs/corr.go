// Package obs provides process-wide observability primitives: W3C trace
// context and span tracing, context correlation propagation for structured
// logging, and pure-stdlib Prometheus metrics.
package obs

import (
	"context"
	"log/slog"
)

// Correlation carries trace, span, run, and work-item identifiers attached to
// a context so logs emitted anywhere in a call tree share the same fields.
type Correlation struct {
	TraceID  string
	SpanID   string
	RunID    string
	WorkItem string
}

type corrKey struct{}

type corrMeta struct {
	runID    string
	workItem string
}

// WithRun attaches runID to ctx. An empty runID is a no-op.
func WithRun(ctx context.Context, runID string) context.Context {
	if runID == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m, _ := ctx.Value(corrKey{}).(corrMeta)
	m.runID = runID
	return context.WithValue(ctx, corrKey{}, m)
}

// WithWorkItem attaches itemID to ctx. An empty itemID is a no-op.
func WithWorkItem(ctx context.Context, itemID string) context.Context {
	if itemID == "" {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	m, _ := ctx.Value(corrKey{}).(corrMeta)
	m.workItem = itemID
	return context.WithValue(ctx, corrKey{}, m)
}

// CorrelationOf returns the correlation identifiers carried by ctx, combining
// trace/span IDs from SpanContextOf with run and work-item metadata.
func CorrelationOf(ctx context.Context) Correlation {
	if ctx == nil {
		return Correlation{}
	}
	m, _ := ctx.Value(corrKey{}).(corrMeta)
	sc := SpanContextOf(ctx)
	return Correlation{
		TraceID:  sc.TraceID,
		SpanID:   sc.SpanID,
		RunID:    m.runID,
		WorkItem: m.workItem,
	}
}

// NewLogHandler wraps inner so every top-level log record automatically
// receives trace_id, span_id, run_id, and work_item from ctx when not already
// present. Returns nil when inner is nil.
func NewLogHandler(inner slog.Handler) slog.Handler {
	if inner == nil {
		return nil
	}
	return &corrHandler{inner: inner}
}

type corrHandler struct {
	inner       slog.Handler
	groupDepth  int
	hasTraceID  bool
	hasSpanID   bool
	hasRunID    bool
	hasWorkItem bool
}

func (h *corrHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *corrHandler) Handle(ctx context.Context, r slog.Record) error {
	if h.groupDepth > 0 {
		return h.inner.Handle(ctx, r)
	}
	c := CorrelationOf(ctx)
	if c == (Correlation{}) {
		return h.inner.Handle(ctx, r)
	}
	hasTrace := h.hasTraceID || c.TraceID == ""
	hasSpan := h.hasSpanID || c.SpanID == ""
	hasRun := h.hasRunID || c.RunID == ""
	hasItem := h.hasWorkItem || c.WorkItem == ""
	if hasTrace && hasSpan && hasRun && hasItem {
		return h.inner.Handle(ctx, r)
	}

	r.Attrs(func(a slog.Attr) bool {
		scanCorrAttr(a, &hasTrace, &hasSpan, &hasRun, &hasItem)
		return !(hasTrace && hasSpan && hasRun && hasItem)
	})
	if hasTrace && hasSpan && hasRun && hasItem {
		return h.inner.Handle(ctx, r)
	}

	var extra [4]slog.Attr
	n := 0
	if !hasTrace {
		extra[n] = slog.String("trace_id", c.TraceID)
		n++
	}
	if !hasSpan {
		extra[n] = slog.String("span_id", c.SpanID)
		n++
	}
	if !hasRun {
		extra[n] = slog.String("run_id", c.RunID)
		n++
	}
	if !hasItem {
		extra[n] = slog.String("work_item", c.WorkItem)
		n++
	}

	cloned := r.Clone()
	cloned.AddAttrs(extra[:n]...)
	return h.inner.Handle(ctx, cloned)
}

func (h *corrHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	next := *h
	next.inner = h.inner.WithAttrs(attrs)
	if h.groupDepth == 0 {
		for _, a := range attrs {
			scanCorrAttr(a, &next.hasTraceID, &next.hasSpanID, &next.hasRunID, &next.hasWorkItem)
		}
	}
	return &next
}

func (h *corrHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	next := *h
	next.inner = h.inner.WithGroup(name)
	next.groupDepth++
	return &next
}

func scanCorrAttr(a slog.Attr, hasTrace, hasSpan, hasRun, hasItem *bool) {
	if a.Key == "" {
		if a.Value.Kind() == slog.KindGroup {
			for _, sub := range a.Value.Group() {
				scanCorrAttr(sub, hasTrace, hasSpan, hasRun, hasItem)
			}
		}
		return
	}
	switch a.Key {
	case "trace_id":
		*hasTrace = true
	case "span_id":
		*hasSpan = true
	case "run_id":
		*hasRun = true
	case "work_item":
		*hasItem = true
	}
}
