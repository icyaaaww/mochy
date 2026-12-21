package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/obs"
)

// TestStartPprof: the listener serves the profile index and stops on close.
func TestStartPprof(t *testing.T) {
	srv, err := startPprof("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := srv.Addr()
	resp, err := testClient.Get("http://" + addr + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("close pprof: %v", err)
	}
	if resp, err := testClient.Get("http://" + addr + "/debug/pprof/"); err == nil {
		resp.Body.Close()
		t.Fatal("listener still serving after stop")
	}
}

func TestOpenLogPropagatesCorrelation(t *testing.T) {
	var buf bytes.Buffer
	logger, _, closeLog, err := openLog(logConfig{Level: "info", Format: "json"}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	defer closeLog()
	const (
		srvTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
		srvSpanID  = "00f067aa0ba902b7"
	)
	ctx := obs.WithSpanContext(context.Background(), obs.SpanContext{
		TraceID: srvTraceID,
		SpanID:  srvSpanID,
		Flags:   obs.TraceFlagSampled,
	})
	ctx = obs.WithRun(ctx, "srv-run-1")
	logger.InfoContext(ctx, "served")
	out := buf.String()
	for _, want := range []string{`"trace_id":"` + srvTraceID + `"`, `"span_id":"` + srvSpanID + `"`, `"run_id":"srv-run-1"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("log %q missing %q", out, want)
		}
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestStartPprofServesMetricsAfterBoot verifies that booting the server with
// --pprof-addr serves both /debug/pprof/* and /metrics on the loopback listener.
func TestStartPprofServesMetricsAfterBoot(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	pr, pw := io.Pipe()
	var stderr syncBuffer
	done := make(chan int, 1)
	go func() {
		defer pw.Close()
		done <- run(ctx, []string{
			"--dsn", "sqlite:" + filepath.Join(dir, "db"),
			"--state-dir", filepath.Join(dir, "state"),
			"--listen", "127.0.0.1:0",
			"--pprof-addr", "127.0.0.1:0",
			"--drain-probe-delay", "0s",
			"--drain-grace", "2s",
		}, func(string) string { return "" }, pw, &stderr)
	}()

	announced := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		if sc.Scan() {
			announced <- sc.Text()
		}
		_, _ = io.Copy(io.Discard, pr)
	}()

	select {
	case <-announced:
	case code := <-done:
		t.Fatalf("server exited early with code %d:\n%s", code, stderr.String())
	case <-time.After(60 * time.Second):
		cancel()
		<-done
		t.Fatalf("timed out waiting for server boot:\n%s", stderr.String())
	}

	var pprofAddr string
	for line := range strings.Lines(stderr.String()) {
		if !strings.Contains(line, "server: serving") {
			continue
		}
		for field := range strings.FieldsSeq(line) {
			if addr, ok := strings.CutPrefix(field, "pprof="); ok {
				pprofAddr = addr
				break
			}
		}
	}
	if pprofAddr == "" {
		cancel()
		<-done
		t.Fatalf("server: serving log missing pprof=<addr>:\n%s", stderr.String())
	}

	pprofResp, err := testClient.Get("http://" + pprofAddr + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		t.Fatalf("GET /debug/pprof/goroutine: %v", err)
	}
	pprofResp.Body.Close()
	if pprofResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /debug/pprof/goroutine status = %d, want 200", pprofResp.StatusCode)
	}

	metricsResp, err := testClient.Get("http://" + pprofAddr + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics on pprof listener: %v", err)
	}
	metricsBody, err := io.ReadAll(metricsResp.Body)
	metricsResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if metricsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics on pprof listener status = %d, want 200", metricsResp.StatusCode)
	}
	for _, want := range []string{"mochy_build_info", "mochy_process_ready 1"} {
		if !strings.Contains(string(metricsBody), want) {
			t.Errorf("pprof /metrics missing %q\n%s", want, string(metricsBody))
		}
	}

	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("server exit code = %d, want 0\n%s", code, stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for server drain:\n%s", stderr.String())
	}
}
