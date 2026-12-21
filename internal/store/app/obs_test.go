package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

func scrapeMetrics(m *obs.Metrics) string {
	var buf bytes.Buffer
	m.WritePrometheus(&buf)
	return buf.String()
}

func TestStoreMetricsInTxAndRead(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	m := obs.NewMetrics(obs.Config{})
	f.db.SetMetrics(m)

	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return nil }); err != nil {
		t.Fatalf("InTx ok: %v", err)
	}
	for _, conflictErr := range []error{
		store.ErrVersionConflict,
		store.ErrSeqConflict,
		store.ErrFenceMismatch,
		store.ErrLeaseLost,
		store.ErrLeaseHeld,
	} {
		err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return conflictErr })
		if !errors.Is(err, conflictErr) {
			t.Fatalf("InTx(%v) = %v", conflictErr, err)
		}
	}
	// Business closure error (no SQL/engine failure) -> aborted.
	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Fatalf("InTx business err = %v", err)
	}
	// Nested InTx -> aborted (not an engine error).
	if err := f.db.InTx(t.Context(), func(ctx context.Context, _ store.Tx) error {
		return f.db.InTx(ctx, func(context.Context, store.Tx) error { return nil })
	}); !errors.Is(err, store.ErrNestedTx) {
		t.Fatalf("nested InTx = %v", err)
	}
	// SQL error inside Tx -> error.
	if err := f.db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec("FAIL")
		return err
	}); !errors.Is(err, errSQL) {
		t.Fatalf("InTx SQL err = %v", err)
	}
	// Begin error -> error.
	f.engine.beginErr = errors.New("secret-sql-param: begin failed")
	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return nil }); err == nil {
		t.Fatal("InTx beginErr = nil")
	}
	f.engine.beginErr = nil
	// Commit error -> error.
	f.engine.commitErr = fmt.Errorf("%w: secret-sql-param", store.ErrCommitUnknown)
	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return nil }); !errors.Is(err, store.ErrCommitUnknown) {
		t.Fatalf("InTx commitErr = %v", err)
	}
	f.engine.commitErr = nil

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.db.InTx(canceledCtx, func(context.Context, store.Tx) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("InTx canceled = %v", err)
	}

	if err := f.db.Read(t.Context(), func(context.Context, store.Snapshot) error { return nil }); err != nil {
		t.Fatalf("Read ok: %v", err)
	}
	// Business closure error on Read -> aborted.
	if err := f.db.Read(t.Context(), func(context.Context, store.Snapshot) error { return errBoom }); !errors.Is(err, errBoom) {
		t.Fatalf("Read business err = %v", err)
	}
	// SQL error inside Read -> error.
	if err := f.db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
		_, err := query.Of(s).Query("FAIL")
		return err
	}); !errors.Is(err, errSQL) {
		t.Fatalf("Read SQL err = %v", err)
	}
	// BeginRead error -> error.
	f.engine.beginReadErr = errors.New("secret-sql-param: begin read failed")
	if err := f.db.Read(t.Context(), func(context.Context, store.Snapshot) error { return nil }); err == nil {
		t.Fatal("Read beginReadErr = nil")
	}
	f.engine.beginReadErr = nil

	out := scrapeMetrics(m)
	for _, want := range []string{
		`mochy_store_ops_total{op="tx",outcome="ok"} 1`,
		`mochy_store_ops_total{op="tx",outcome="conflict"} 5`,
		`mochy_store_ops_total{op="tx",outcome="aborted"} 3`,
		`mochy_store_ops_total{op="tx",outcome="error"} 3`,
		`mochy_store_ops_total{op="tx",outcome="canceled"} 1`,
		`mochy_store_op_duration_seconds_count{op="tx"} 13`,
		`mochy_store_ops_total{op="read",outcome="ok"} 1`,
		`mochy_store_ops_total{op="read",outcome="aborted"} 1`,
		`mochy_store_ops_total{op="read",outcome="error"} 2`,
		`mochy_store_op_duration_seconds_count{op="read"} 4`,
		`mochy_store_tx_redos_total 0`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\ngot:\n%s", want, out)
		}
	}
}

func TestStoreMetricsTxRedo(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	m := obs.NewMetrics(obs.Config{})
	f.db.SetMetrics(m)

	f.engine.faults = []commitFault{
		{err: fmt.Errorf("%w: busy", store.ErrRetryable)},
	}
	runs := 0
	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error {
		runs++
		return nil
	}); err != nil {
		t.Fatalf("InTx redo: %v", err)
	}
	if runs != 2 {
		t.Fatalf("runs = %d, want 2", runs)
	}

	out := scrapeMetrics(m)
	for _, want := range []string{
		`mochy_store_ops_total{op="tx",outcome="ok"} 1`,
		`mochy_store_tx_redos_total 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\ngot:\n%s", want, out)
		}
	}
}

type spanCollector struct {
	mu    sync.Mutex
	spans []obs.SpanData
}

func (c *spanCollector) export(s obs.SpanData) {
	c.mu.Lock()
	c.spans = append(c.spans, s)
	c.mu.Unlock()
}

func (c *spanCollector) list() []obs.SpanData {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]obs.SpanData, len(c.spans))
	copy(out, c.spans)
	return out
}

func findAttr(attrs []obs.Attr, key string) (obs.Attr, bool) {
	for _, a := range attrs {
		if a.Key == key {
			return a, true
		}
	}
	return obs.Attr{}, false
}

func TestStoreTracingUntracedEmitsNoSpans(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	var col spanCollector
	tr := obs.NewTracer(obs.TracerConfig{
		Now:    func() time.Time { return time.Unix(100, 0).UTC() },
		Export: col.export,
	})
	f.db.SetTracer(tr)

	if err := f.db.InTx(t.Context(), func(context.Context, store.Tx) error { return nil }); err != nil {
		t.Fatalf("InTx: %v", err)
	}
	if err := f.db.Read(t.Context(), func(context.Context, store.Snapshot) error { return nil }); err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got := col.list(); len(got) != 0 {
		t.Fatalf("untraced ops emitted %d spans, want 0: %+v", len(got), got)
	}
}

func TestStoreTracingTxAndReadSpans(t *testing.T) {
	f := newFixture(t, store.EngineSQLite)
	var col spanCollector
	tr := obs.NewTracer(obs.TracerConfig{
		Now:    func() time.Time { return time.Unix(200, 0).UTC() },
		Export: col.export,
	})
	var db store.DB = struct {
		*DB
		isolate
	}{DB: f.db}
	store.AttachTracer(db, tr)

	parentCtx, parentSpan := tr.Start(t.Context(), "parent", obs.SpanKindServer)
	parentSC := obs.SpanContextOf(parentCtx)
	defer parentSpan.End(nil)

	// Retryable commit fault produces 1 redo on store.tx and propagates child SpanContext.
	f.engine.faults = []commitFault{
		{err: fmt.Errorf("%w: busy", store.ErrRetryable)},
	}
	var insideTxSC obs.SpanContext
	if err := db.InTx(parentCtx, func(ctx context.Context, _ store.Tx) error {
		insideTxSC = obs.SpanContextOf(ctx)
		return nil
	}); err != nil {
		t.Fatalf("InTx redo: %v", err)
	}

	// Optimistic conflict should NOT mark the span failed.
	if err := db.InTx(parentCtx, func(context.Context, store.Tx) error {
		return store.ErrVersionConflict
	}); !errors.Is(err, store.ErrVersionConflict) {
		t.Fatalf("InTx conflict = %v", err)
	}

	// Domain error returned by fn -> aborted, span NOT failed.
	if err := db.InTx(parentCtx, func(context.Context, store.Tx) error {
		return errors.New("secret-sql-param: domain failure")
	}); err == nil {
		t.Fatal("InTx domain error = nil")
	}

	// SQL failure inside Tx -> error, span failed with bounded class (no raw text).
	f.engine.sqlErr = errors.New("secret-sql-param: syntax error")
	if err := db.InTx(parentCtx, func(_ context.Context, tx store.Tx) error {
		_, err := query.Of(tx).Exec("FAIL")
		return err
	}); err == nil {
		t.Fatal("InTx sql error = nil")
	}
	f.engine.sqlErr = nil

	// Commit unknown -> error, span failed with "commit_unknown".
	f.engine.commitErr = fmt.Errorf("%w: secret-sql-param", store.ErrCommitUnknown)
	if err := db.InTx(parentCtx, func(context.Context, store.Tx) error {
		return nil
	}); !errors.Is(err, store.ErrCommitUnknown) {
		t.Fatalf("InTx commit unknown = %v", err)
	}
	f.engine.commitErr = nil

	// Successful Read emits store.read inheriting parent TraceID/ParentSpanID.
	var insideReadSC obs.SpanContext
	if err := db.Read(parentCtx, func(ctx context.Context, _ store.Snapshot) error {
		insideReadSC = obs.SpanContextOf(ctx)
		return nil
	}); err != nil {
		t.Fatalf("Read ok: %v", err)
	}

	// Domain error on Read -> aborted, span NOT failed.
	if err := db.Read(parentCtx, func(context.Context, store.Snapshot) error {
		return errBoom
	}); !errors.Is(err, errBoom) {
		t.Fatalf("Read domain error = %v", err)
	}

	// Retryable BeginRead error -> error, span failed with "retryable" (no raw text).
	f.engine.beginReadErr = fmt.Errorf("%w: secret-sql-param", store.ErrRetryable)
	if err := db.Read(parentCtx, func(context.Context, store.Snapshot) error {
		return nil
	}); !errors.Is(err, store.ErrRetryable) {
		t.Fatalf("Read retryable = %v", err)
	}
	f.engine.beginReadErr = nil

	spans := col.list()
	if len(spans) != 8 {
		t.Fatalf("got %d spans, want 8: %+v", len(spans), spans)
	}

	checkChild := func(sp obs.SpanData, wantName, wantOutcome string, wantErr bool, wantErrMsg string) {
		t.Helper()
		if sp.Name != wantName {
			t.Errorf("span Name = %q, want %q", sp.Name, wantName)
		}
		if sp.Kind != obs.SpanKindInternal {
			t.Errorf("span %q Kind = %v, want Internal", sp.Name, sp.Kind)
		}
		if sp.TraceID != parentSC.TraceID {
			t.Errorf("span %q TraceID = %q, want %q", sp.Name, sp.TraceID, parentSC.TraceID)
		}
		if sp.ParentSpanID != parentSC.SpanID {
			t.Errorf("span %q ParentSpanID = %q, want %q", sp.Name, sp.ParentSpanID, parentSC.SpanID)
		}
		if eng, ok := findAttr(sp.Attrs, "mochy.store.engine"); !ok || eng.Str != string(store.EngineSQLite) {
			t.Errorf("span %q engine attr = (%+v, %v), want sqlite", sp.Name, eng, ok)
		}
		if out, ok := findAttr(sp.Attrs, "mochy.store.outcome"); !ok || out.Str != wantOutcome {
			t.Errorf("span %q outcome attr = (%+v, %v), want %q", sp.Name, out, ok, wantOutcome)
		}
		if sp.Err != wantErr || sp.ErrMsg != wantErrMsg {
			t.Errorf("span %q Err=(%v, %q), want (%v, %q)", sp.Name, sp.Err, sp.ErrMsg, wantErr, wantErrMsg)
		}
		if strings.Contains(sp.ErrMsg, "secret-sql-param") {
			t.Errorf("span %q ErrMsg leaked raw error text: %q", sp.Name, sp.ErrMsg)
		}
	}

	checkChild(spans[0], "store.tx", "ok", false, "")
	if redos, ok := findAttr(spans[0].Attrs, "mochy.store.redos"); !ok || redos.Int != 1 {
		t.Errorf("store.tx redos = (%+v, %v), want 1", redos, ok)
	}
	if insideTxSC.TraceID != parentSC.TraceID || insideTxSC.SpanID != spans[0].SpanID {
		t.Errorf("inside InTx SpanContext = %+v, want TraceID=%q SpanID=%q", insideTxSC, parentSC.TraceID, spans[0].SpanID)
	}

	checkChild(spans[1], "store.tx", "conflict", false, "")
	if redos, ok := findAttr(spans[1].Attrs, "mochy.store.redos"); !ok || redos.Int != 0 {
		t.Errorf("conflict store.tx redos = (%+v, %v), want 0", redos, ok)
	}

	checkChild(spans[2], "store.tx", "aborted", false, "")
	checkChild(spans[3], "store.tx", "error", true, "sql_error")
	checkChild(spans[4], "store.tx", "error", true, "commit_unknown")

	checkChild(spans[5], "store.read", "ok", false, "")
	if insideReadSC.TraceID != parentSC.TraceID || insideReadSC.SpanID != spans[5].SpanID {
		t.Errorf("inside Read SpanContext = %+v, want TraceID=%q SpanID=%q", insideReadSC, parentSC.TraceID, spans[5].SpanID)
	}

	checkChild(spans[6], "store.read", "aborted", false, "")
	checkChild(spans[7], "store.read", "error", true, "retryable")
}

func TestStoreMetricsLivenessEvents(t *testing.T) {
	f := newFixtureConfig(t, store.EngineSQLite, shortConfig)
	m := obs.NewMetrics(obs.Config{})
	f.db.SetMetrics(m)

	// Record peer_expired when a previously observed live peer disappears.
	f.procs.mu.Lock()
	f.procs.rows["peer-1"] = true
	beforeRenews := f.procs.renews
	f.procs.mu.Unlock()
	f.db.proc.poke()
	waitFor(t, "peer observed by renewal", func() bool {
		f.procs.mu.Lock()
		defer f.procs.mu.Unlock()
		return f.procs.renews >= beforeRenews+2
	})
	f.procs.kill("peer-1")
	f.db.proc.poke()
	waitFor(t, "peer_expired metric", func() bool {
		return strings.Contains(scrapeMetrics(m), `mochy_store_liveness_events_total{event="peer_expired"} 1`)
	})

	// Record renew_failed on transient renewal error, then self_stopped past 2/3 TTL.
	held, done := f.db.Process().Hold(t.Context(), "k")
	defer done()
	f.procs.failRenew(errors.New("transient db failure"))
	f.db.proc.poke()
	waitFor(t, "renew_failed metric", func() bool {
		return strings.Contains(scrapeMetrics(m), `mochy_store_liveness_events_total{event="renew_failed"}`)
	})
	select {
	case <-held.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("held ctx survived self-stop")
	}
	waitFor(t, "self_stopped metric", func() bool {
		return strings.Contains(scrapeMetrics(m), `mochy_store_liveness_events_total{event="self_stopped"} 1`)
	})
	f.procs.failRenew(nil)
}
