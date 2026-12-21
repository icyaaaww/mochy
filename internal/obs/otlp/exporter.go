package otlp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/obs"
)

const (
	defaultBatchSize        = 128
	defaultFlushInterval    = 2 * time.Second
	defaultTimeout          = 5 * time.Second
	defaultQueueCap         = 2048
	drainTimeout            = 3 * time.Second
	maxRespBodyBytes        = 16 << 10
	maxPartialSuccessMsgLen = 256
)

// Exporter batches obs.SpanData values and posts them as OTLP/HTTP JSON to a
// configured collector endpoint.
type Exporter struct {
	cfg           Config
	logEndpoint   string
	rawQuery      string
	fragment      string
	resourceAttrs []keyValue
	metrics       *obs.Metrics

	mu        sync.RWMutex
	closed    bool
	ch        chan obs.SpanData
	stop      chan struct{}
	done      chan struct{}
	closeOnce sync.Once
}

// NewExporter creates and starts a background batching Exporter.
func NewExporter(cfg Config, metrics *obs.Metrics) (*Exporter, error) {
	u, err := parseEndpointURL(strings.TrimSpace(cfg.Endpoint))
	if err != nil {
		return nil, err
	}
	cfg.Endpoint = u.String()
	if cfg.ServiceName == "" {
		cfg.ServiceName = "mochy"
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = defaultBatchSize
	}
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = defaultFlushInterval
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: cfg.Timeout}
	}
	if len(cfg.Headers) > 0 {
		cfg.Headers = maps.Clone(cfg.Headers)
	}

	resAttrs := []keyValue{strKV("service.name", cfg.ServiceName)}
	if cfg.InstanceID != "" {
		resAttrs = append(resAttrs, strKV("service.instance.id", cfg.InstanceID))
	}
	if cfg.Version != "" {
		resAttrs = append(resAttrs, strKV("service.version", cfg.Version))
	}
	if cfg.Form != "" {
		resAttrs = append(resAttrs, strKV("mochy.form", cfg.Form))
	}
	if cfg.Engine != "" {
		resAttrs = append(resAttrs, strKV("mochy.engine", cfg.Engine))
	}

	e := &Exporter{
		cfg:           cfg,
		logEndpoint:   cfg.RedactedEndpoint(),
		rawQuery:      u.RawQuery,
		fragment:      u.Fragment,
		resourceAttrs: resAttrs,
		metrics:       metrics,
		ch:            make(chan obs.SpanData, defaultQueueCap),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
	}
	go e.run()
	return e, nil
}

// Enqueue queues a completed span for export without blocking. If the exporter
// is closed or its bounded queue is full, the span is dropped and counted.
func (e *Exporter) Enqueue(s obs.SpanData) {
	if e == nil {
		return
	}
	e.mu.RLock()
	if e.closed {
		e.mu.RUnlock()
		e.metrics.IncTraceSpansDropped(1)
		return
	}
	select {
	case e.ch <- s:
		e.mu.RUnlock()
	default:
		e.mu.RUnlock()
		e.metrics.IncTraceSpansDropped(1)
	}
}

// Close flushes remaining buffered spans (bounded by a 3s shutdown timeout)
// and waits for the background worker to exit. Close is idempotent.
func (e *Exporter) Close() error {
	if e == nil {
		return nil
	}
	e.closeOnce.Do(func() {
		e.mu.Lock()
		e.closed = true
		close(e.stop)
		e.mu.Unlock()
		<-e.done
	})
	return nil
}

func (e *Exporter) run() {
	ticker := time.NewTicker(e.cfg.FlushInterval)
	defer ticker.Stop()
	defer close(e.done)

	batch := make([]obs.SpanData, 0, e.cfg.BatchSize)
	flush := func(ctx context.Context) {
		if len(batch) == 0 {
			return
		}
		e.sendBatch(ctx, batch)
		clear(batch)
		batch = batch[:0]
	}

	for {
		select {
		case sp := <-e.ch:
			batch = append(batch, sp)
			if len(batch) >= e.cfg.BatchSize {
				flush(context.Background())
			}
		case <-ticker.C:
			flush(context.Background())
		case <-e.stop:
			drainCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
			defer cancel()
			for {
				select {
				case sp := <-e.ch:
					batch = append(batch, sp)
					if len(batch) >= e.cfg.BatchSize {
						flush(drainCtx)
					}
				default:
					flush(drainCtx)
					return
				}
			}
		}
	}
}

func (e *Exporter) sendBatch(parent context.Context, batch []obs.SpanData) {
	payload := e.buildPayload(batch)
	body, err := json.Marshal(payload)
	if err != nil {
		e.metrics.IncTraceSpansExported("error", int64(len(batch)))
		slog.Warn("obs/otlp: export spans failed", "endpoint", e.logEndpoint, "spans", len(batch), "err", err)
		return
	}

	ctx, cancel := context.WithTimeout(parent, e.cfg.Timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.cfg.Endpoint, bytes.NewReader(body))
	if err != nil {
		e.metrics.IncTraceSpansExported("error", int64(len(batch)))
		slog.Warn("obs/otlp: export spans failed", "endpoint", e.logEndpoint, "spans", len(batch), "err", e.sanitizeErr(err))
		return
	}
	for k, v := range e.cfg.Headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := e.cfg.Client.Do(req)
	if err != nil {
		e.metrics.IncTraceSpansExported("error", int64(len(batch)))
		slog.Warn("obs/otlp: export spans failed", "endpoint", e.logEndpoint, "spans", len(batch), "err", e.sanitizeErr(err))
		return
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxRespBodyBytes))
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // drain remainder for keep-alive
		_ = resp.Body.Close()                                       // best-effort close after reading response
		if readErr != nil {
			slog.Warn("obs/otlp: read export response failed", "endpoint", e.logEndpoint, "err", e.sanitizeErr(readErr))
		}
		e.recordSuccess(len(batch), bodyBytes)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)) // drain body to allow HTTP keep-alive reuse
	_ = resp.Body.Close()                                       // best-effort close after draining error response
	e.metrics.IncTraceSpansExported("error", int64(len(batch)))
	slog.Warn("obs/otlp: export spans failed", "endpoint", e.logEndpoint, "spans", len(batch), "status", resp.StatusCode)
}

func (e *Exporter) recordSuccess(batchLen int, bodyBytes []byte) {
	var parsed exportTraceResponse
	if len(bytes.TrimSpace(bodyBytes)) > 0 {
		if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
			slog.Warn("obs/otlp: decode export response failed", "endpoint", e.logEndpoint, "err", err)
		}
	}
	if parsed.PartialSuccess != nil && parsed.PartialSuccess.RejectedSpans > 0 {
		rejected := min(int64(parsed.PartialSuccess.RejectedSpans), int64(batchLen))
		accepted := int64(batchLen) - rejected
		if accepted > 0 {
			e.metrics.IncTraceSpansExported("ok", accepted)
		}
		e.metrics.IncTraceSpansExported("rejected", rejected)
		msg := truncateUTF8(e.scrubRawEndpoint(parsed.PartialSuccess.ErrorMessage), maxPartialSuccessMsgLen)
		slog.Warn("obs/otlp: collector partially rejected spans",
			"endpoint", e.logEndpoint,
			"accepted", accepted,
			"rejected", rejected,
			"msg", msg,
		)
		return
	}
	e.metrics.IncTraceSpansExported("ok", int64(batchLen))
}

func (e *Exporter) sanitizeErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Op + " " + strconv.Quote(e.logEndpoint) + ": " + e.scrubRawEndpoint(ue.Err.Error())
	}
	return e.scrubRawEndpoint(err.Error())
}

func (e *Exporter) scrubRawEndpoint(msg string) string {
	if e.cfg.Endpoint != "" && e.cfg.Endpoint != e.logEndpoint {
		msg = strings.ReplaceAll(msg, e.cfg.Endpoint, e.logEndpoint)
	}
	if e.rawQuery != "" {
		msg = strings.ReplaceAll(msg, e.rawQuery, "<redacted>")
	}
	if e.fragment != "" {
		msg = strings.ReplaceAll(msg, e.fragment, "<redacted>")
	}
	return msg
}
