package otlp_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/obs"
	"github.com/mochyai/mochy/internal/obs/otlp"
)

func TestResolveConfig(t *testing.T) {
	// Disabled when neither endpoint is provided.
	if cfg, err := otlp.ResolveConfig(otlp.RawConfig{}); err != nil || cfg != nil {
		t.Fatalf("empty ResolveConfig = (%+v, %v), want (nil, nil)", cfg, err)
	}

	// Base endpoint appends /v1/traces unless already present.
	cases := []struct {
		name string
		raw  otlp.RawConfig
		want string
		svc  string
	}{
		{
			name: "base host appends path",
			raw:  otlp.RawConfig{Endpoint: "http://127.0.0.1:4318"},
			want: "http://127.0.0.1:4318/v1/traces",
			svc:  "mochy",
		},
		{
			name: "base with prefix appends path",
			raw:  otlp.RawConfig{Endpoint: "https://otlp.example.com/collector/", DefaultService: "mochy-server"},
			want: "https://otlp.example.com/collector/v1/traces",
			svc:  "mochy-server",
		},
		{
			name: "base already ending in v1/traces",
			raw:  otlp.RawConfig{Endpoint: "https://otlp.example.com/v1/traces", ServiceName: "custom-svc", DefaultService: "mochy-server"},
			want: "https://otlp.example.com/v1/traces",
			svc:  "custom-svc",
		},
		{
			name: "traces endpoint overrides base and keeps custom path",
			raw: otlp.RawConfig{
				Endpoint:       "http://ignored:4318",
				TracesEndpoint: "https://traces.example.com/custom/ingest",
			},
			want: "https://traces.example.com/custom/ingest",
			svc:  "mochy",
		},
		{
			name: "traces endpoint with root path preserved verbatim",
			raw:  otlp.RawConfig{TracesEndpoint: "http://127.0.0.1:4318/"},
			want: "http://127.0.0.1:4318/",
			svc:  "mochy",
		},
		{
			name: "traces endpoint with empty path preserved verbatim",
			raw:  otlp.RawConfig{TracesEndpoint: "http://127.0.0.1:4318"},
			want: "http://127.0.0.1:4318",
			svc:  "mochy",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := otlp.ResolveConfig(tc.raw)
			if err != nil || cfg == nil {
				t.Fatalf("ResolveConfig = (%+v, %v)", cfg, err)
			}
			if cfg.Endpoint != tc.want || cfg.ServiceName != tc.svc {
				t.Fatalf("got endpoint=%q svc=%q, want %q/%q", cfg.Endpoint, cfg.ServiceName, tc.want, tc.svc)
			}
		})
	}

	// Headers parsing uses RFC 3986 percent-decoding (PathUnescape), preserving
	// literal '+' (e.g. Base64 tokens) while decoding %20 to space.
	cfg, err := otlp.ResolveConfig(otlp.RawConfig{
		Endpoint: "http://127.0.0.1:4318",
		Headers:  kernel.NewSecret("Authorization=Basic%20dXNlcjph+b/c==, x-tenant=acme+corp"),
	})
	if err != nil || cfg == nil {
		t.Fatalf("ResolveConfig with headers: (%+v, %v)", cfg, err)
	}
	if cfg.Headers["Authorization"] != "Basic dXNlcjph+b/c==" || cfg.Headers["x-tenant"] != "acme+corp" {
		t.Fatalf("parsed headers = %v", cfg.Headers)
	}

	// OTEL_EXPORTER_OTLP_TRACES_ENDPOINT via env is preserved verbatim.
	envRaw := otlp.RawFromFlagsAndEnv("", false, "", false, "", false, "mochy", func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT" {
			return "https://collector.example.com/custom-root"
		}
		return ""
	})
	envCfg, err := otlp.ResolveConfig(envRaw)
	if err != nil || envCfg == nil || envCfg.Endpoint != "https://collector.example.com/custom-root" {
		t.Fatalf("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT resolve = (%+v, %v)", envCfg, err)
	}
}

func TestResolveConfigRejectsBadInputsWithoutSecretLeak(t *testing.T) {
	const (
		secretPass  = "super-secret-url-pass-999"
		secretToken = "super-secret-header-tok-888"
	)

	// Embedded URL credentials must fail with specific message and zero leakage.
	_, err := otlp.ResolveConfig(otlp.RawConfig{
		Endpoint: "https://admin:" + secretPass + "@collector.example.com:4318",
	})
	if err == nil {
		t.Fatal("expected error for endpoint with credentials")
	}
	if !strings.Contains(err.Error(), "otlp endpoint must not contain credentials") {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(err.Error(), secretPass) || strings.Contains(err.Error(), "admin") {
		t.Fatalf("error leaked credentials: %v", err)
	}

	badEndpoints := []string{
		"http://admin:" + secretPass + "@bad host",
		"grpc://127.0.0.1:4317",
		"ftp://127.0.0.1:4318",
		"http://",
		"http://:4318",
		"/relative/path",
	}
	for _, ep := range badEndpoints {
		_, err := otlp.ResolveConfig(otlp.RawConfig{Endpoint: ep})
		if err == nil {
			t.Errorf("endpoint %q unexpectedly succeeded", ep)
			continue
		}
		if strings.Contains(err.Error(), secretPass) {
			t.Errorf("endpoint error leaked secret: %v", err)
		}
	}

	badHeaders := []string{
		"no-equals-" + secretToken,
		"=missing-key-" + secretToken,
		"Bad Key=" + secretToken,
		"X-Test=" + secretToken + "%ZZ",
		"X-Test=" + secretToken + "%0d%0aInjected:yes",
		"X-Test=" + secretToken + "\nInjected:yes",
	}
	for _, h := range badHeaders {
		_, err := otlp.ResolveConfig(otlp.RawConfig{
			Endpoint: "http://127.0.0.1:4318",
			Headers:  kernel.NewSecret(h),
		})
		if err == nil {
			t.Errorf("header %q unexpectedly succeeded", h)
			continue
		}
		if strings.Contains(err.Error(), secretToken) {
			t.Errorf("header error leaked secret value: %v", err)
		}
	}
}

func TestExporterWireFormatAndHeaders(t *testing.T) {
	type capturedReq struct {
		ct      string
		auth    string
		tenant  string
		payload map[string]any
	}
	gotCh := make(chan capturedReq, 4)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		var payload map[string]any
		if err := json.Unmarshal(body, &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		gotCh <- capturedReq{
			ct:      r.Header.Get("Content-Type"),
			auth:    r.Header.Get("Authorization"),
			tenant:  r.Header.Get("X-Tenant"),
			payload: payload,
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	metrics := obs.NewMetrics(obs.Config{})
	exp, err := otlp.NewExporter(otlp.Config{
		Endpoint:      srv.URL + "/v1/traces",
		Headers:       map[string]string{"Authorization": "Bearer secret-tok", "X-Tenant": "acme"},
		ServiceName:   "mochy-server",
		InstanceID:    "inst-42",
		Version:       "0.8.0",
		Form:          "cloud",
		Engine:        "postgres",
		BatchSize:     2,
		FlushInterval: time.Hour,
		Timeout:       2 * time.Second,
		Client:        srv.Client(),
	}, metrics)
	if err != nil {
		t.Fatalf("NewExporter: %v", err)
	}

	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	exp.Enqueue(obs.SpanData{
		TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
		SpanID:  "00f067aa0ba902b7",
		Name:    "GET /api/runs",
		Kind:    obs.SpanKindServer,
		Start:   t0,
		End:     t0.Add(15 * time.Millisecond),
		Attrs: []obs.Attr{
			obs.String("empty", ""),
			obs.Int("status", 0),
			obs.Bool("ok", false),
		},
	})
	exp.Enqueue(obs.SpanData{
		TraceID:      "4bf92f3577b34da6a3ce929d0e0e4736",
		SpanID:       "11f067aa0ba902b8",
		ParentSpanID: "00f067aa0ba902b7",
		Name:         "store.query",
		Kind:         obs.SpanKindClient,
		Start:        t0.Add(2 * time.Millisecond),
		End:          t0.Add(10 * time.Millisecond),
		Err:          true,
		ErrMsg:       "db timeout",
	})

	var req capturedReq
	select {
	case req = <-gotCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for OTLP batch POST")
	}
	if err := exp.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close is idempotent.
	if err := exp.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}

	if req.ct != "application/json" || req.auth != "Bearer secret-tok" || req.tenant != "acme" {
		t.Fatalf("headers = (%q, %q, %q)", req.ct, req.auth, req.tenant)
	}

	rs := req.payload["resourceSpans"].([]any)[0].(map[string]any)
	resAttrs := attrMap(rs["resource"].(map[string]any)["attributes"].([]any))
	if resAttrs["service.name"]["stringValue"] != "mochy-server" ||
		resAttrs["service.instance.id"]["stringValue"] != "inst-42" ||
		resAttrs["service.version"]["stringValue"] != "0.8.0" ||
		resAttrs["mochy.form"]["stringValue"] != "cloud" ||
		resAttrs["mochy.engine"]["stringValue"] != "postgres" {
		t.Fatalf("unexpected resource attributes: %+v", resAttrs)
	}

	ss := rs["scopeSpans"].([]any)[0].(map[string]any)
	scope := ss["scope"].(map[string]any)
	if scope["name"] != "mochy/obs" || scope["version"] != "0.8.0" {
		t.Fatalf("unexpected scope: %+v", scope)
	}

	spans := ss["spans"].([]any)
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}

	s0 := spans[0].(map[string]any)
	if _, hasParent := s0["parentSpanId"]; hasParent {
		t.Fatalf("root span should omit parentSpanId: %+v", s0)
	}
	if s0["traceId"] != "4bf92f3577b34da6a3ce929d0e0e4736" || s0["spanId"] != "00f067aa0ba902b7" {
		t.Fatalf("span0 IDs: %+v", s0)
	}
	if s0["kind"] != float64(obs.SpanKindServer) {
		t.Fatalf("span0 kind = %v", s0["kind"])
	}
	if _, ok := s0["startTimeUnixNano"].(string); !ok {
		t.Fatalf("startTimeUnixNano not string: %T", s0["startTimeUnixNano"])
	}
	if _, ok := s0["endTimeUnixNano"].(string); !ok {
		t.Fatalf("endTimeUnixNano not string: %T", s0["endTimeUnixNano"])
	}
	st0 := s0["status"].(map[string]any)
	if st0["code"] != float64(1) {
		t.Fatalf("span0 status = %+v, want code 1", st0)
	}
	a0 := attrMap(s0["attributes"].([]any))
	if a0["empty"]["stringValue"] != "" ||
		a0["status"]["intValue"] != "0" ||
		a0["ok"]["boolValue"] != false {
		t.Fatalf("span0 zero-value attributes lost or wrong: %+v", a0)
	}

	s1 := spans[1].(map[string]any)
	if s1["parentSpanId"] != "00f067aa0ba902b7" {
		t.Fatalf("span1 parentSpanId = %v", s1["parentSpanId"])
	}
	st1 := s1["status"].(map[string]any)
	if st1["code"] != float64(2) || st1["message"] != "db timeout" {
		t.Fatalf("span1 status = %+v, want code 2 + db timeout", st1)
	}

	prom := scrape(metrics)
	if !strings.Contains(prom, `mochy_trace_spans_exported_total{outcome="ok"} 2`) {
		t.Fatalf("metrics missing ok export count:\n%s", prom)
	}
	if !strings.Contains(prom, `mochy_trace_spans_dropped_total 0`) {
		t.Fatalf("metrics dropped != 0:\n%s", prom)
	}
}

func TestExporterPeriodicFlushCloseDrainAndDrops(t *testing.T) {
	var mu sync.Mutex
	received := 0
	gotBatch := make(chan int, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			ResourceSpans []struct {
				ScopeSpans []struct {
					Spans []json.RawMessage `json:"spans"`
				} `json:"scopeSpans"`
			} `json:"resourceSpans"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		n := len(payload.ResourceSpans[0].ScopeSpans[0].Spans)
		mu.Lock()
		received += n
		mu.Unlock()
		gotBatch <- n
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	metrics := obs.NewMetrics(obs.Config{})
	exp, err := otlp.NewExporter(otlp.Config{
		Endpoint:      srv.URL + "/v1/traces",
		BatchSize:     100,
		FlushInterval: 20 * time.Millisecond,
		Timeout:       2 * time.Second,
		Client:        srv.Client(),
	}, metrics)
	if err != nil {
		t.Fatal(err)
	}

	// Periodic ticker flushes single span below BatchSize.
	exp.Enqueue(obs.SpanData{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Name: "tick"})
	select {
	case n := <-gotBatch:
		if n != 1 {
			t.Fatalf("periodic flush count = %d, want 1", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for periodic flush")
	}

	// Close drains remaining buffered spans.
	exp2, err := otlp.NewExporter(otlp.Config{
		Endpoint:      srv.URL + "/v1/traces",
		BatchSize:     100,
		FlushInterval: time.Hour,
		Timeout:       2 * time.Second,
		Client:        srv.Client(),
	}, metrics)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		exp2.Enqueue(obs.SpanData{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Name: "drain"})
	}
	if err := exp2.Close(); err != nil {
		t.Fatal(err)
	}
	if err := exp.Close(); err != nil {
		t.Fatal(err)
	}

	// Enqueue after Close increments dropped counter without panicking.
	exp2.Enqueue(obs.SpanData{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Name: "after-close"})

	mu.Lock()
	total := received
	mu.Unlock()
	if total != 4 {
		t.Fatalf("total received = %d, want 4", total)
	}
	prom := scrape(metrics)
	if !strings.Contains(prom, `mochy_trace_spans_dropped_total 1`) {
		t.Fatalf("expected 1 dropped span after Close:\n%s", prom)
	}
}

func TestExporterQueueOverflowAndErrorLoggingRedactsHeaders(t *testing.T) {
	const secretHeader = "secret-bearer-token-xyz"

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	metrics := obs.NewMetrics(obs.Config{})
	exp, err := otlp.NewExporter(otlp.Config{
		Endpoint:      srv.URL + "/v1/traces",
		Headers:       map[string]string{"Authorization": "Bearer " + secretHeader},
		BatchSize:     128,
		FlushInterval: time.Hour,
		Timeout:       2 * time.Second,
		Client:        srv.Client(),
	}, metrics)
	if err != nil {
		t.Fatal(err)
	}

	// Fill first batch to trigger HTTP POST and wait until worker is blocked inside Client.Do.
	for range 128 {
		exp.Enqueue(obs.SpanData{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Name: "block"})
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("worker did not enter HTTP handler")
	}

	// Overfill the 2048-capacity channel while worker is blocked.
	for range 2100 {
		exp.Enqueue(obs.SpanData{TraceID: "4bf92f3577b34da6a3ce929d0e0e4736", SpanID: "00f067aa0ba902b7", Name: "flood"})
	}

	close(release)
	if err := exp.Close(); err != nil {
		t.Fatal(err)
	}

	prom := scrape(metrics)
	if !strings.Contains(prom, `mochy_trace_spans_exported_total{outcome="error"}`) {
		t.Fatalf("expected error export metric on 500:\n%s", prom)
	}
	if strings.Contains(prom, `mochy_trace_spans_dropped_total 0`) {
		t.Fatalf("expected non-zero dropped spans on queue overflow:\n%s", prom)
	}
	logs := logBuf.String()
	if !strings.Contains(logs, "obs/otlp: export spans failed") {
		t.Fatalf("expected warning log on 500, got: %s", logs)
	}
	if strings.Contains(logs, secretHeader) {
		t.Fatalf("warning log leaked secret header: %s", logs)
	}
}

func TestExporterTransportErrorRedactsEndpointQuery(t *testing.T) {
	const (
		querySecret = "query-token-never-log"
		fragSecret  = "frag-token-never-log"
	)
	cfg := otlp.Config{
		Endpoint:      "http://127.0.0.1:1/v1/traces?api_key=" + querySecret + "#" + fragSecret,
		BatchSize:     1,
		FlushInterval: time.Hour,
		Timeout:       2 * time.Second,
	}
	if got := cfg.RedactedEndpoint(); got != "http://127.0.0.1:1/v1/traces" {
		t.Fatalf("RedactedEndpoint() = %q, want http://127.0.0.1:1/v1/traces", got)
	}
	if got := (&otlp.Config{Endpoint: "https://user:pass@collector.example/v1/traces?tok=1"}).RedactedEndpoint(); got != "https://collector.example/v1/traces" {
		t.Fatalf("RedactedEndpoint() with userinfo = %q", got)
	}
	if got := (&otlp.Config{}).RedactedEndpoint(); got != "" {
		t.Fatalf("empty RedactedEndpoint() = %q, want empty", got)
	}
	var nilCfg *otlp.Config
	if got := nilCfg.RedactedEndpoint(); got != "" {
		t.Fatalf("nil RedactedEndpoint() = %q, want empty", got)
	}

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	metrics := obs.NewMetrics(obs.Config{})
	exp, err := otlp.NewExporter(cfg, metrics)
	if err != nil {
		t.Fatal(err)
	}
	exp.Enqueue(obs.SpanData{
		TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
		SpanID:  "00f067aa0ba902b7",
		Name:    "test.span",
		Kind:    obs.SpanKindInternal,
	})
	if err := exp.Close(); err != nil {
		t.Fatal(err)
	}

	logs := logBuf.String()
	if !strings.Contains(logs, "obs/otlp: export spans failed") {
		t.Fatalf("expected transport warning log, got: %s", logs)
	}
	if !strings.Contains(logs, "http://127.0.0.1:1/v1/traces") {
		t.Fatalf("expected redacted endpoint in warning log, got: %s", logs)
	}
	for _, secret := range []string{querySecret, fragSecret, "api_key"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("transport warning log leaked %q: %s", secret, logs)
		}
	}
}

func TestExporterPartialSuccess(t *testing.T) {
	const querySecret = "partial-secret-tok"
	longMsg := "rejected: api_key=" + querySecret + " " + strings.Repeat("错", 100)

	responses := []string{
		`{"partialSuccess":{"rejectedSpans":2,"errorMessage":"bad attr"}}`,
		`{"partialSuccess":{"rejectedSpans":"10","errorMessage":` + mustJSON(t, longMsg) + `}}`,
		`{"partialSuccess":{"rejectedSpans":0}}`,
	}
	var mu sync.Mutex
	callIdx := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		respBody := responses[callIdx]
		callIdx++
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	metrics := obs.NewMetrics(obs.Config{})
	exp, err := otlp.NewExporter(otlp.Config{
		Endpoint:      srv.URL + "/v1/traces?api_key=" + querySecret,
		BatchSize:     3,
		FlushInterval: time.Hour,
		Timeout:       2 * time.Second,
		Client:        srv.Client(),
	}, metrics)
	if err != nil {
		t.Fatal(err)
	}

	// 3 batches of 3 spans each:
	// Batch 1 (numeric rejected=2): ok += 1, rejected += 2
	// Batch 2 (string rejected="10", clamped to 3): ok += 0, rejected += 3
	// Batch 3 (rejected=0): ok += 3, rejected += 0
	// Totals: ok = 4, rejected = 5.
	for range 9 {
		exp.Enqueue(obs.SpanData{
			TraceID: "4bf92f3577b34da6a3ce929d0e0e4736",
			SpanID:  "00f067aa0ba902b7",
			Name:    "partial.span",
		})
	}
	if err := exp.Close(); err != nil {
		t.Fatal(err)
	}

	prom := scrape(metrics)
	if !strings.Contains(prom, `mochy_trace_spans_exported_total{outcome="ok"} 4`) {
		t.Fatalf("expected ok=4, got:\n%s", prom)
	}
	if !strings.Contains(prom, `mochy_trace_spans_exported_total{outcome="rejected"} 5`) {
		t.Fatalf("expected rejected=5, got:\n%s", prom)
	}

	lines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 partial rejection warnings, got %d:\n%s", len(lines), logBuf.String())
	}
	if strings.Contains(logBuf.String(), querySecret) {
		t.Fatalf("partial rejection warning leaked query secret:\n%s", logBuf.String())
	}
	if !strings.Contains(lines[1], "obs/otlp: collector partially rejected spans") {
		t.Fatalf("missing partial rejection warning message: %s", lines[1])
	}
	var second map[string]any
	if err := json.Unmarshal([]byte(lines[1]), &second); err != nil {
		t.Fatalf("unmarshal warning log: %v", err)
	}
	msg, _ := second["msg"].(string)
	if len(msg) == 0 || len(msg) > 256 || !utf8.ValidString(msg) {
		t.Fatalf("truncated partial rejection msg invalid (len=%d, valid=%v): %q", len(msg), utf8.ValidString(msg), msg)
	}
	if !strings.Contains(msg, "<redacted>") {
		t.Fatalf("expected redacted query marker in partial rejection msg: %q", msg)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func attrMap(list []any) map[string]map[string]any {
	out := make(map[string]map[string]any, len(list))
	for _, item := range list {
		kv := item.(map[string]any)
		out[kv["key"].(string)] = kv["value"].(map[string]any)
	}
	return out
}

func scrape(m *obs.Metrics) string {
	var buf bytes.Buffer
	m.WritePrometheus(&buf)
	return buf.String()
}
