package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/work/domain"
)

func scrapeWorkMetrics(m *obs.Metrics) string {
	var buf bytes.Buffer
	m.WritePrometheus(&buf)
	return buf.String()
}

func (e *env) processWithMetrics(holder domain.HolderID, m *obs.Metrics) *Process {
	opts := testOpts()
	opts.Metrics = m
	return NewProcess(newFakeLive(holder), opts)
}

func TestWorkAttemptMetricsAndCorrelation(t *testing.T) {
	m := obs.NewMetrics(obs.Config{})

	started := make(chan struct{})
	release := make(chan struct{})
	gotItem := make(chan string, 1)

	var e *env
	h := handlerFunc(func(ctx context.Context, _ AttemptInput) domain.Outcome {
		gotItem <- obs.CorrelationOf(ctx).WorkItem
		close(started)
		<-release
		e.clock.AdvanceTo(e.clock.Now().Add(250 * time.Millisecond))
		return domain.Outcome{Kind: domain.OutcomeSucceeded}
	})
	e = newEnv(t, h, 1)
	p := e.processWithMetrics("h1", m)
	id := e.enqueue(t, "")
	_, done := e.start(t, p, id)

	<-started
	mid := scrapeWorkMetrics(m)
	if !strings.Contains(mid, `mochy_work_inflight_attempts{kind="k"} 1`) {
		t.Fatalf("inflight while running not 1:\n%s", mid)
	}
	close(release)
	<-done

	if got := <-gotItem; got != string(id) {
		t.Fatalf("WorkItem correlation = %q, want %q", got, id)
	}
	out := scrapeWorkMetrics(m)
	for _, want := range []string{
		`mochy_work_inflight_attempts{kind="k"} 0`,
		`mochy_work_attempts_total{kind="k",outcome="succeeded"} 1`,
		`mochy_work_attempt_duration_seconds_sum{kind="k",outcome="succeeded"} 0.25`,
		`mochy_work_attempt_duration_seconds_count{kind="k",outcome="succeeded"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\ngot:\n%s", want, out)
		}
	}
}

func TestWorkAttemptOutcomeMetrics(t *testing.T) {
	t.Run("failed and panic", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		step := 0
		h := handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			step++
			if step == 1 {
				return domain.Outcome{Kind: domain.OutcomeFailed}
			}
			panic("boom")
		})
		e := newEnv(t, h, 1)
		p := e.processWithMetrics("h1", m)

		_, done1 := e.start(t, p, e.enqueue(t, "k1"))
		<-done1
		_, done2 := e.start(t, p, e.enqueue(t, "k2"))
		<-done2

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_inflight_attempts{kind="k"} 0`,
			`mochy_work_attempts_total{kind="k",outcome="failed"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="panic"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
	})

	t.Run("yielded when draining", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			t.Error("handler should not run while draining")
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		}), 1)
		p := e.processWithMetrics("h1", m)
		p.beginDrain()

		_, done := e.start(t, p, e.enqueue(t, ""))
		<-done

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_inflight_attempts{kind="k"} 0`,
			`mochy_work_attempts_total{kind="k",outcome="yielded"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
	})

	t.Run("timed out past grace", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			m := obs.NewMetrics(obs.Config{})
			release := make(chan struct{})
			started := make(chan struct{})
			h := handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
				close(started)
				<-release
				return domain.Outcome{Kind: domain.OutcomeSucceeded}
			})
			e := newEnv(t, h, 1)
			p := e.processWithMetrics("h1", m)
			id := e.enqueue(t, "")
			_, done := e.start(t, p, id)
			<-started
			e.clock.AdvanceTo(testStart.Add(testKindSpec().Timeout))
			<-time.After(p.opts.TimeoutGrace)
			synctest.Wait()
			close(release)
			<-done

			out := scrapeWorkMetrics(m)
			for _, want := range []string{
				`mochy_work_inflight_attempts{kind="k"} 0`,
				`mochy_work_attempts_total{kind="k",outcome="timed_out"} 1`,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("metrics missing %q\ngot:\n%s", want, out)
				}
			}
		})
	})

	t.Run("aborted on self-stop", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		h := newBlocking(domain.Outcome{Kind: domain.OutcomeFailed})
		e := newEnv(t, h, 1)
		p := e.processWithMetrics("h1", m)
		_, done := e.start(t, p, e.enqueue(t, ""))
		<-h.started
		p.live.(*fakeLive).stop()
		<-h.cause
		<-done

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_inflight_attempts{kind="k"} 0`,
			`mochy_work_attempts_total{kind="k",outcome="aborted"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
	})
}

type workSpanCollector struct {
	mu    sync.Mutex
	spans []obs.SpanData
}

func (c *workSpanCollector) export(s obs.SpanData) {
	c.mu.Lock()
	c.spans = append(c.spans, s)
	c.mu.Unlock()
}

func (c *workSpanCollector) list() []obs.SpanData {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]obs.SpanData, len(c.spans))
	copy(out, c.spans)
	return out
}

func findWorkAttr(attrs []obs.Attr, key string) (obs.Attr, bool) {
	for _, a := range attrs {
		if a.Key == key {
			return a, true
		}
	}
	return obs.Attr{}, false
}

func (e *env) processWithTracer(holder domain.HolderID, tr *obs.Tracer) *Process {
	opts := testOpts()
	opts.Tracer = tr
	return NewProcess(newFakeLive(holder), opts)
}

func TestWorkAttemptTracing(t *testing.T) {
	t.Run("inherits remote traceparent and propagates into handler", func(t *testing.T) {
		const (
			wantTraceID  = "0123456789abcdef0123456789abcdef"
			wantParentID = "fedcba9876543210"
			traceparent  = "00-" + wantTraceID + "-" + wantParentID + "-01"
		)
		var col workSpanCollector
		gotSC := make(chan obs.SpanContext, 1)
		h := handlerFunc(func(ctx context.Context, _ AttemptInput) domain.Outcome {
			gotSC <- obs.SpanContextOf(ctx)
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		})
		e := newEnv(t, h, 1)
		reg, err := e.kinds.Lookup("k")
		if err != nil {
			t.Fatal(err)
		}
		reg.TraceParent = func(payload []byte) string { return string(payload) }
		e.kinds.kinds["k"] = reg

		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		p := e.processWithTracer("h1", tr)
		id, _, err := e.queue().EnqueueTx(t.Context(), nil, EnqueueReq{
			Kind:    "k",
			Payload: []byte(traceparent),
		})
		if err != nil {
			t.Fatal(err)
		}
		in, done := e.start(t, p, id)
		<-done

		spans := col.list()
		if len(spans) != 1 {
			t.Fatalf("got %d spans, want 1: %+v", len(spans), spans)
		}
		sp := spans[0]
		if sp.Name != "work.attempt k" || sp.Kind != obs.SpanKindConsumer {
			t.Errorf("span header = (%q, %v), want (work.attempt k, Consumer)", sp.Name, sp.Kind)
		}
		if sp.TraceID != wantTraceID || sp.ParentSpanID != wantParentID {
			t.Errorf("span trace/parent = (%q, %q), want (%q, %q)", sp.TraceID, sp.ParentSpanID, wantTraceID, wantParentID)
		}
		if sp.Err {
			t.Errorf("unexpected span error: %q", sp.ErrMsg)
		}
		sc := <-gotSC
		if sc.TraceID != wantTraceID || sc.SpanID != sp.SpanID {
			t.Errorf("handler SpanContext = %+v, want TraceID=%q SpanID=%q", sc, wantTraceID, sp.SpanID)
		}
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.kind"); !ok || a.Str != "k" {
			t.Errorf("mochy.work.kind = (%+v, %v), want k", a, ok)
		}
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.item"); !ok || a.Str != string(id) {
			t.Errorf("mochy.work.item = (%+v, %v), want %q", a, ok, id)
		}
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.attempt_no"); !ok || a.Int != int64(in.No) {
			t.Errorf("mochy.work.attempt_no = (%+v, %v), want %d", a, ok, in.No)
		}
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.outcome"); !ok || a.Str != "succeeded" {
			t.Errorf("mochy.work.outcome = (%+v, %v), want succeeded", a, ok)
		}
	})

	t.Run("starts fresh root trace without TraceParent", func(t *testing.T) {
		var col workSpanCollector
		gotSC := make(chan obs.SpanContext, 1)
		h := handlerFunc(func(ctx context.Context, _ AttemptInput) domain.Outcome {
			gotSC <- obs.SpanContextOf(ctx)
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		})
		e := newEnv(t, h, 1)
		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		p := e.processWithTracer("h1", tr)
		_, done := e.start(t, p, e.enqueue(t, ""))
		<-done

		spans := col.list()
		if len(spans) != 1 {
			t.Fatalf("got %d spans, want 1", len(spans))
		}
		sp := spans[0]
		if sp.ParentSpanID != "" {
			t.Errorf("ParentSpanID = %q, want empty for root trace", sp.ParentSpanID)
		}
		sc := <-gotSC
		if !sc.Valid() || sc.TraceID != sp.TraceID || sc.SpanID != sp.SpanID {
			t.Errorf("handler SpanContext = %+v, want valid matching span (%q, %q)", sc, sp.TraceID, sp.SpanID)
		}
	})

	t.Run("marks failed panic timed_out as error and yielded as ok", func(t *testing.T) {
		var col workSpanCollector
		step := 0
		h := handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			step++
			if step == 1 {
				return domain.Outcome{Kind: domain.OutcomeFailed}
			}
			panic("boom")
		})
		e := newEnv(t, h, 1)
		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		p := e.processWithTracer("h1", tr)

		_, done1 := e.start(t, p, e.enqueue(t, "k1"))
		<-done1
		_, done2 := e.start(t, p, e.enqueue(t, "k2"))
		<-done2

		p.beginDrain()
		_, done3 := e.start(t, p, e.enqueue(t, "k3"))
		<-done3

		spans := col.list()
		if len(spans) != 3 {
			t.Fatalf("got %d spans, want 3: %+v", len(spans), spans)
		}
		for i, want := range []struct {
			outcome string
			err     bool
		}{
			{"failed", true},
			{"panic", true},
			{"yielded", false},
		} {
			sp := spans[i]
			if a, ok := findWorkAttr(sp.Attrs, "mochy.work.outcome"); !ok || a.Str != want.outcome {
				t.Errorf("span[%d] outcome = (%+v, %v), want %q", i, a, ok, want.outcome)
			}
			if sp.Err != want.err {
				t.Errorf("span[%d] Err = %v (msg=%q), want %v", i, sp.Err, sp.ErrMsg, want.err)
			}
			if want.err && sp.ErrMsg != want.outcome {
				t.Errorf("span[%d] ErrMsg = %q, want %q", i, sp.ErrMsg, want.outcome)
			}
		}
	})

	t.Run("marks timed_out as error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var col workSpanCollector
			release := make(chan struct{})
			started := make(chan struct{})
			h := handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
				close(started)
				<-release
				return domain.Outcome{Kind: domain.OutcomeSucceeded}
			})
			e := newEnv(t, h, 1)
			tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
			p := e.processWithTracer("h1", tr)
			_, done := e.start(t, p, e.enqueue(t, ""))
			<-started
			e.clock.AdvanceTo(testStart.Add(testKindSpec().Timeout))
			<-time.After(p.opts.TimeoutGrace)
			synctest.Wait()
			close(release)
			<-done

			spans := col.list()
			if len(spans) != 1 {
				t.Fatalf("got %d spans, want 1", len(spans))
			}
			sp := spans[0]
			if a, ok := findWorkAttr(sp.Attrs, "mochy.work.outcome"); !ok || a.Str != "timed_out" {
				t.Errorf("outcome = (%+v, %v), want timed_out", a, ok)
			}
			if !sp.Err || sp.ErrMsg != "timed_out" {
				t.Errorf("Err = (%v, %q), want (true, timed_out)", sp.Err, sp.ErrMsg)
			}
		})
	})
}

type lockedBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestWorkStoppedSchedulerLitmus(t *testing.T) {
	m := obs.NewMetrics(obs.Config{})
	e := newEnv(t, noop, 1)
	q := e.queue()
	q.SetMetrics(m)

	// Rollback must not increment mochy_work_enqueued_total.
	rbTx := newClaimTx()
	if _, created, err := q.EnqueueTx(t.Context(), rbTx, EnqueueReq{
		Kind: "k", Key: "rolled-back", Payload: []byte("p"),
	}); err != nil || !created {
		t.Fatalf("EnqueueTx rollback = (%v, %v)", created, err)
	}
	rbTx.end(false)

	// Commit increments mochy_work_enqueued_total once; dedupe resubmit does not.
	tx := newClaimTx()
	if _, created, err := q.EnqueueTx(t.Context(), tx, EnqueueReq{
		Kind: "k", Key: "item-1", Payload: []byte("p"),
	}); err != nil || !created {
		t.Fatalf("EnqueueTx commit = (%v, %v)", created, err)
	}
	if strings.Contains(scrapeWorkMetrics(m), `mochy_work_enqueued_total{kind="k"}`) {
		t.Fatal("enqueued counter incremented before commit")
	}
	tx.end(true)

	dupTx := newClaimTx()
	if _, created, err := q.EnqueueTx(t.Context(), dupTx, EnqueueReq{
		Kind: "k", Key: "item-1", Payload: []byte("p"),
	}); err != nil || created {
		t.Fatalf("EnqueueTx duplicate = (%v, %v)", created, err)
	}
	dupTx.end(true)

	out := scrapeWorkMetrics(m)
	for _, want := range []string{
		`mochy_work_scheduler_running 0`,
		`mochy_work_enqueued_total{kind="k"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics missing %q\ngot:\n%s", want, out)
		}
	}
	if strings.Contains(out, `mochy_work_claims_total{`) {
		t.Errorf("unexpected claims without ClaimLoop:\n%s", out)
	}
}

func TestWorkSchedulerAndClaimMetrics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		release := make(chan struct{})
		started := make(chan domain.ItemID, 8)
		h := handlerFunc(func(_ context.Context, in AttemptInput) domain.Outcome {
			started <- in.ItemID
			<-release
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		})
		e := newEnv(t, h, 1)
		p := e.processWithMetrics("h1", m)

		// Enqueue a scheduled item due at testStart, then advance clock 2s before loop claims it.
		schedID := e.enqueue(t, "sched")
		e.clock.AdvanceTo(testStart.Add(2 * time.Second))

		// Inject one Candidates error before the first successful round.
		e.items.failNext("Candidates", errors.New("db unavailable"))

		stop, done := runLoop(t, e, p)
		synctest.Wait()

		// Running gauge is 1; error round happened and did not update last_round timestamp.
		duringErr := scrapeWorkMetrics(m)
		if !strings.Contains(duringErr, `mochy_work_scheduler_running 1`) {
			t.Fatalf("scheduler_running not 1 while running:\n%s", duringErr)
		}
		if !strings.Contains(duringErr, `mochy_work_scheduler_rounds_total{outcome="error"} 1`) {
			t.Fatalf("missing error round:\n%s", duringErr)
		}
		if !strings.Contains(duringErr, `mochy_work_scheduler_last_round_timestamp_seconds 0`) {
			t.Fatalf("error round updated last_round timestamp:\n%s", duringErr)
		}

		// Wake loop to claim schedID at testStart+2s (wait = 2s).
		e.hints.ready(testStart)
		if got := <-started; got != schedID {
			t.Fatalf("started = %q, want %q", got, schedID)
		}
		synctest.Wait()

		// While the only slot is busy, another ready hint produces a no_slots round.
		e.hints.ready(testStart)
		synctest.Wait()

		// Finish schedID so the slot frees up.
		close(release)
		synctest.Wait()

		// Takeover claim: dead holder "dead-h" holds an item whose Due is stale
		// (5s old); takeover must increment claims without recording wait time.
		takeoverID := e.enqueue(t, "takeover")
		e.claimAs(t, "dead-h", takeoverID)
		e.clock.AdvanceTo(testStart.Add(7 * time.Second))
		e.items.kill("dead-h")
		e.hints.resync()
		synctest.Wait()
		if got := <-started; got != takeoverID {
			t.Fatalf("takeover started = %q, want %q", got, takeoverID)
		}

		// Local claim via ClaimLocal.In (must record mode="local" without wait time).
		localID := e.enqueue(t, "local")
		if !claimNow(e, p, localID) {
			t.Fatal("ClaimLocal = false")
		}
		if got := <-started; got != localID {
			t.Fatalf("local started = %q, want %q", got, localID)
		}
		synctest.Wait()

		lastRoundTS := e.clock.Now().Unix()
		stop()
		<-done

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_scheduler_running 0`,
			`mochy_work_scheduler_rounds_total{outcome="error"} 1`,
			`mochy_work_scheduler_rounds_total{outcome="no_slots"}`,
			`mochy_work_scheduler_rounds_total{outcome="ok"}`,
			fmt.Sprintf(`mochy_work_scheduler_last_round_timestamp_seconds %d`, lastRoundTS),
			`mochy_work_claims_total{kind="k",mode="scheduled"} 1`,
			`mochy_work_claims_total{kind="k",mode="takeover"} 1`,
			`mochy_work_claims_total{kind="k",mode="local"} 1`,
			`mochy_work_claim_wait_seconds_count{kind="k"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
		// Only schedID (waited 2s) records claim wait; takeover and local do not.
		if !strings.Contains(out, `mochy_work_claim_wait_seconds_sum{kind="k"} 2`) {
			t.Errorf("expected claim wait sum 2s:\n%s", out)
		}
	})
}

func TestWorkEndCommitOutcomesAndCorrelatedLogs(t *testing.T) {
	t.Run("end failure records end_failed, fails span, and logs trace_id and work_item", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		var col workSpanCollector
		var logs lockedBuf

		e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		}), 1)
		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		opts := testOpts()
		opts.Metrics = m
		opts.Tracer = tr
		opts.Logger = slog.New(obs.NewLogHandler(slog.NewJSONHandler(&logs, nil)))
		p := NewProcess(newFakeLive("h1"), opts)

		e.items.failNext("End", errors.New("db write timeout"))
		id := e.enqueue(t, "k1")
		_, done := e.start(t, p, id)
		<-done

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_end_commits_total{kind="k",outcome="failed"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="end_failed"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
		if strings.Contains(out, `mochy_work_attempts_total{kind="k",outcome="succeeded"}`) {
			t.Errorf("end failure must not record succeeded:\n%s", out)
		}

		spans := col.list()
		if len(spans) != 1 {
			t.Fatalf("got %d spans, want 1", len(spans))
		}
		sp := spans[0]
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.outcome"); !ok || a.Str != "end_failed" {
			t.Errorf("span outcome = (%+v, %v), want end_failed", a, ok)
		}
		if !sp.Err || sp.ErrMsg != "end_failed" {
			t.Errorf("span Err = (%v, %q), want (true, end_failed)", sp.Err, sp.ErrMsg)
		}

		logOut := logs.String()
		for _, want := range []string{
			`"work: end failed`,
			`"trace_id":"` + sp.TraceID + `"`,
			`"span_id":"` + sp.SpanID + `"`,
			`"work_item":"` + string(id) + `"`,
		} {
			if !strings.Contains(logOut, want) {
				t.Errorf("log missing %q\ngot:\n%s", want, logOut)
			}
		}
	})

	t.Run("end superseded records superseded without failing span", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		var col workSpanCollector
		var logs lockedBuf

		e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			return domain.Outcome{Kind: domain.OutcomeSucceeded}
		}), 1)
		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		opts := testOpts()
		opts.Metrics = m
		opts.Tracer = tr
		opts.Logger = slog.New(obs.NewLogHandler(slog.NewJSONHandler(&logs, nil)))
		p := NewProcess(newFakeLive("h1"), opts)

		e.items.failNext("End", domain.ErrStaleAttempt)
		id := e.enqueue(t, "k2")
		_, done := e.start(t, p, id)
		<-done

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_end_commits_total{kind="k",outcome="superseded"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="superseded"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}
		if strings.Contains(out, `mochy_work_attempts_total{kind="k",outcome="succeeded"}`) {
			t.Errorf("superseded end must not record succeeded:\n%s", out)
		}

		spans := col.list()
		if len(spans) != 1 {
			t.Fatalf("got %d spans, want 1", len(spans))
		}
		sp := spans[0]
		if a, ok := findWorkAttr(sp.Attrs, "mochy.work.outcome"); !ok || a.Str != "superseded" {
			t.Errorf("span outcome = (%+v, %v), want superseded", a, ok)
		}
		if sp.Err {
			t.Errorf("superseded span unexpectedly marked failed: %q", sp.ErrMsg)
		}

		logOut := logs.String()
		for _, want := range []string{
			`"work: attempt already superseded"`,
			`"trace_id":"` + sp.TraceID + `"`,
			`"work_item":"` + string(id) + `"`,
		} {
			if !strings.Contains(logOut, want) {
				t.Errorf("log missing %q\ngot:\n%s", want, logOut)
			}
		}
	})

	t.Run("recorded outcome counts committed end and panic log carries correlation", func(t *testing.T) {
		m := obs.NewMetrics(obs.Config{})
		var col workSpanCollector
		var logs lockedBuf

		step := 0
		e := newEnv(t, handlerFunc(func(context.Context, AttemptInput) domain.Outcome {
			step++
			if step == 1 {
				return domain.Outcome{Kind: domain.OutcomeSucceeded, Recorded: true}
			}
			panic("boom")
		}), 1)
		tr := obs.NewTracer(obs.TracerConfig{Now: e.clock.Now, Export: col.export})
		opts := testOpts()
		opts.Metrics = m
		opts.Tracer = tr
		opts.Logger = slog.New(obs.NewLogHandler(slog.NewJSONHandler(&logs, nil)))
		p := NewProcess(newFakeLive("h1"), opts)

		_, done1 := e.start(t, p, e.enqueue(t, "k3"))
		<-done1
		panicID := e.enqueue(t, "k4")
		_, done2 := e.start(t, p, panicID)
		<-done2

		// Early drain-yield path with End failure.
		p.beginDrain()
		e.items.failNext("End", errors.New("drain end fail"))
		drainID := e.enqueue(t, "k5")
		_, done3 := e.start(t, p, drainID)
		<-done3

		out := scrapeWorkMetrics(m)
		for _, want := range []string{
			`mochy_work_end_commits_total{kind="k",outcome="committed"} 2`,
			`mochy_work_end_commits_total{kind="k",outcome="failed"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="succeeded"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="panic"} 1`,
			`mochy_work_attempts_total{kind="k",outcome="end_failed"} 1`,
		} {
			if !strings.Contains(out, want) {
				t.Errorf("metrics missing %q\ngot:\n%s", want, out)
			}
		}

		spans := col.list()
		if len(spans) != 3 {
			t.Fatalf("got %d spans, want 3", len(spans))
		}
		panicSpan, drainSpan := spans[1], spans[2]
		if !drainSpan.Err || drainSpan.ErrMsg != "end_failed" {
			t.Errorf("drain end_failed span Err=(%v, %q), want (true, end_failed)", drainSpan.Err, drainSpan.ErrMsg)
		}

		logOut := logs.String()
		for _, want := range []string{
			`"work: handler panic"`,
			`"trace_id":"` + panicSpan.TraceID + `"`,
			`"work_item":"` + string(panicID) + `"`,
			`"trace_id":"` + drainSpan.TraceID + `"`,
			`"work_item":"` + string(drainID) + `"`,
		} {
			if !strings.Contains(logOut, want) {
				t.Errorf("log missing %q\ngot:\n%s", want, logOut)
			}
		}
	})
}
