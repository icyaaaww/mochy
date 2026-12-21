package obs

import (
	"context"
	"slices"
	"sync"
	"time"
)

const maxSpanErrorLen = 256

// SpanKind mirrors OpenTelemetry's OTLP SpanKind enum values.
type SpanKind int

const (
	SpanKindInternal SpanKind = 1
	SpanKindServer   SpanKind = 2
	SpanKindClient   SpanKind = 3
	SpanKindProducer SpanKind = 4
	SpanKindConsumer SpanKind = 5
)

// AttrKind discriminates the active typed field of an Attr.
type AttrKind uint8

const (
	AttrString AttrKind = iota + 1
	AttrInt
	AttrBool
)

// Attr is a typed key-value attribute attached to a span.
type Attr struct {
	Key  string
	Kind AttrKind
	Str  string
	Int  int64
	Bool bool
}

// String constructs a string span attribute.
func String(k, v string) Attr { return Attr{Key: k, Kind: AttrString, Str: v} }

// Int constructs an int64 span attribute.
func Int(k string, v int64) Attr { return Attr{Key: k, Kind: AttrInt, Int: v} }

// Bool constructs a bool span attribute.
func Bool(k string, v bool) Attr { return Attr{Key: k, Kind: AttrBool, Bool: v} }

// SpanData is the immutable snapshot of a completed span handed to a Tracer's
// Export callback.
type SpanData struct {
	TraceID      string
	SpanID       string
	ParentSpanID string
	Name         string
	Kind         SpanKind
	Start        time.Time
	End          time.Time
	Attrs        []Attr
	Err          bool
	ErrMsg       string
}

// TracerConfig configures a Tracer. Now supplies span start and end
// timestamps; Export receives sampled, non-dropped completed spans.
type TracerConfig struct {
	Now    func() time.Time
	Export func(SpanData)
}

// Tracer starts spans and exports completed ones. A nil *Tracer is a no-op.
type Tracer struct {
	now    func() time.Time
	export func(SpanData)
}

// NewTracer constructs a Tracer from cfg.
func NewTracer(cfg TracerConfig) *Tracer {
	return &Tracer{
		now:    cfg.Now,
		export: cfg.Export,
	}
}

// Start begins a child span of any valid SpanContext in ctx, or starts a new
// sampled root trace otherwise, and returns a derived context carrying the new
// SpanContext. Calling Start on a nil Tracer returns (ctx, nil). When no Export
// callback is configured or the trace is unsampled, Start avoids allocating a
// Span and returns (ctx, nil) after propagating trace context as needed.
func (t *Tracer) Start(ctx context.Context, name string, kind SpanKind, attrs ...Attr) (context.Context, *Span) {
	if t == nil {
		return ctx, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	parent := SpanContextOf(ctx)
	if parent.Valid() && (t.export == nil || !parent.Sampled()) && kind != SpanKindServer && kind != SpanKindConsumer {
		return ctx, nil
	}
	var traceID, parentSpanID string
	var flags uint8
	if parent.Valid() {
		traceID = parent.TraceID
		parentSpanID = parent.SpanID
		flags = parent.Flags
	} else {
		traceID = mintHexID(16)
		flags = TraceFlagSampled
	}
	spanID := mintHexID(8)
	sc := SpanContext{
		TraceID: traceID,
		SpanID:  spanID,
		Flags:   flags,
	}
	if t.export == nil || flags&TraceFlagSampled == 0 {
		return WithSpanContext(ctx, sc), nil
	}

	var start time.Time
	if t.now != nil {
		start = t.now()
	}
	sp := &Span{
		tracer:       t,
		traceID:      traceID,
		spanID:       spanID,
		parentSpanID: parentSpanID,
		name:         name,
		kind:         kind,
		start:        start,
		flags:        flags,
		attrs:        slices.Clone(attrs),
	}
	return WithSpanContext(ctx, sc), sp
}

// Span represents an active traced operation. Every method is safe on a nil
// receiver and safe for concurrent calls.
type Span struct {
	tracer       *Tracer
	traceID      string
	spanID       string
	parentSpanID string
	name         string
	kind         SpanKind
	start        time.Time
	flags        uint8

	mu      sync.Mutex
	attrs   []Attr
	dropped bool
	err     bool
	errMsg  string
	ended   bool
	endOnce sync.Once
}

// SetAttrs appends attrs to the span if it has not ended yet.
func (s *Span) SetAttrs(attrs ...Attr) {
	if s == nil || len(attrs) == 0 {
		return
	}
	s.mu.Lock()
	if !s.ended {
		s.attrs = append(s.attrs, attrs...)
	}
	s.mu.Unlock()
}

// Drop suppresses export of the span when End is called.
func (s *Span) Drop() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.dropped = true
	s.mu.Unlock()
}

// Fail marks the span as failed and records msg (truncated to 256 UTF-8 bytes)
// when non-empty.
func (s *Span) Fail(msg string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.ended {
		s.err = true
		if msg != "" {
			s.errMsg = truncateUTF8(msg, maxSpanErrorLen)
		}
	}
	s.mu.Unlock()
}

// End finishes the span once, recording err (truncated to 256 UTF-8 bytes) when
// non-nil and exporting the snapshot when sampled, not dropped, and an Export
// callback is configured.
func (s *Span) End(err error) {
	if s == nil {
		return
	}
	s.endOnce.Do(func() {
		var end time.Time
		if s.tracer != nil && s.tracer.now != nil {
			end = s.tracer.now()
		}
		s.mu.Lock()
		s.ended = true
		if err != nil {
			s.err = true
			s.errMsg = truncateUTF8(err.Error(), maxSpanErrorLen)
		}
		shouldExport := !s.dropped && s.flags&TraceFlagSampled != 0 && s.tracer != nil && s.tracer.export != nil
		var data SpanData
		if shouldExport {
			data = SpanData{
				TraceID:      s.traceID,
				SpanID:       s.spanID,
				ParentSpanID: s.parentSpanID,
				Name:         s.name,
				Kind:         s.kind,
				Start:        s.start,
				End:          end,
				Attrs:        slices.Clone(s.attrs),
				Err:          s.err,
				ErrMsg:       s.errMsg,
			}
		}
		s.mu.Unlock()
		if shouldExport {
			s.tracer.export(data)
		}
	})
}
