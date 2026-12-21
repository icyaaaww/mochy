package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/obs"
	obspprof "github.com/mochyai/mochy/internal/obs/pprof"
)

func TestLogHandlerPlainHasNoEscapes(t *testing.T) {
	var buf bytes.Buffer
	slog.New(newLogHandler(&buf, false, false, slog.LevelInfo)).Warn("disconnected; reconnecting", "in", "1s", "err", errors.New("boom"))
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("plain output has ANSI escapes: %q", out)
	}
	for _, want := range []string{"level=WARN", `msg="disconnected; reconnecting"`, "in=1s", "err=boom"} {
		if !strings.Contains(out, want) {
			t.Errorf("plain output %q lacks %q", out, want)
		}
	}
}

func TestLogHandlerTerminal(t *testing.T) {
	for _, color := range []bool{true, false} {
		var buf bytes.Buffer
		slog.New(newLogHandler(&buf, true, color, slog.LevelInfo)).Warn("disconnected", "err", errors.New("boom"))
		out := buf.String()
		if got := strings.Contains(out, "\x1b["); got != color {
			t.Errorf("color=%v: escapes=%v in %q", color, got, out)
		}
		if !strings.Contains(out, "WRN") || !strings.Contains(out, "boom") {
			t.Errorf("color=%v: %q lacks the level or the error", color, out)
		}
	}
}

// An error is red whichever package logged it, under any key.
func TestLogHandlerPaintsErrors(t *testing.T) {
	var plain, painted bytes.Buffer
	slog.New(newLogHandler(&plain, true, true, slog.LevelInfo)).Info("op", "why", "boom")
	slog.New(newLogHandler(&painted, true, true, slog.LevelInfo)).Info("op", "why", errors.New("boom"))
	if plain.String() == painted.String() || !strings.Contains(painted.String(), "boom") {
		t.Fatalf("an error is styled like a string: %q vs %q", painted.String(), plain.String())
	}
}

func TestLogHandlerLevelFiltersDebug(t *testing.T) {
	for _, tty := range []bool{false, true} {
		var quiet, verbose bytes.Buffer
		slog.New(newLogHandler(&quiet, tty, false, slog.LevelInfo)).Debug("fs.resolve", "path", "/tmp")
		slog.New(newLogHandler(&verbose, tty, false, slog.LevelDebug)).Debug("fs.resolve", "path", "/tmp")
		if quiet.Len() != 0 {
			t.Errorf("tty=%v info level printed debug record: %q", tty, quiet.String())
		}
		if !strings.Contains(verbose.String(), "fs.resolve") {
			t.Errorf("tty=%v debug level dropped debug record: %q", tty, verbose.String())
		}
	}
}

// Files and /dev/null (a character device, but no terminal) get plain text.
func TestDetectTermNotATerminal(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	for _, w := range []*os.File{f, null} {
		if got := detectTerm(w); got.tty || got.color {
			t.Errorf("%s: %+v, want plain", w.Name(), got)
		}
	}
}

func TestUIPlainKeepsTheWords(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	u := newUI(f)
	u.printf("%s%s %s\n", u.okMark(), u.badge("ABCD-EFGH"), u.dim("(copied)"))
	u.fail(errors.New("boom"))
	l := u.wait("Waiting", time.Now().Add(10*time.Minute))
	l.problem(errors.New("ignored on a file"))
	l.end()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	want := "ABCD-EFGH (copied)\nmochy: boom\nWaiting (expires in 10 minutes)...\n"
	if string(data) != want {
		t.Fatalf("plain ui wrote %q, want %q", data, want)
	}
}

func TestDurations(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Minute:             "10 minutes",
		10*time.Minute - time.Second: "10 minutes", // as when shown just after the start
		80 * time.Second:             "1 minute",
		45 * time.Second:             "45 seconds",
	} {
		if got := humanDuration(d); got != want {
			t.Errorf("humanDuration(%s) = %q, want %q", d, got, want)
		}
	}
	for d, want := range map[time.Duration]string{
		9*time.Minute + 41*time.Second: "9:41",
		5 * time.Second:                "0:05",
		-time.Second:                   "0:00",
	} {
		if got := clock(d); got != want {
			t.Errorf("clock(%s) = %q, want %q", d, got, want)
		}
	}
}

func TestLogHandlerPropagatesCorrelation(t *testing.T) {
	const (
		cliTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
		cliSpanID  = "00f067aa0ba902b7"
	)
	ctx := obs.WithSpanContext(context.Background(), obs.SpanContext{
		TraceID: cliTraceID,
		SpanID:  cliSpanID,
		Flags:   obs.TraceFlagSampled,
	})
	ctx = obs.WithRun(ctx, "cli-run-1")
	for _, tty := range []bool{false, true} {
		var buf bytes.Buffer
		slog.New(newLogHandler(&buf, tty, false, slog.LevelInfo)).InfoContext(ctx, "connected")
		out := buf.String()
		for _, want := range []string{"trace_id=" + cliTraceID, "span_id=" + cliSpanID, "run_id=cli-run-1"} {
			if !strings.Contains(out, want) {
				t.Errorf("tty=%v log %q missing %q", tty, out, want)
			}
		}
	}
}

func TestStartPprofFromEnv(t *testing.T) {
	srv, err := startPprofFromEnv(func(string) string { return "" })
	if err != nil || srv != nil {
		t.Fatalf("empty env = (%v, %v), want (nil, nil)", srv, err)
	}
	for _, bad := range []string{":6060", "0.0.0.0:6060", "10.0.0.1:6060", "127.0.0.1"} {
		_, err := startPprofFromEnv(func(k string) string {
			if k == "MOCHY_PPROF_ADDR" {
				return bad
			}
			return ""
		})
		if !errors.Is(err, obspprof.ErrNotLoopback) {
			t.Fatalf("addr %q err = %v, want ErrNotLoopback", bad, err)
		}
	}
	srv, err = startPprofFromEnv(func(k string) string {
		if k == "MOCHY_PPROF_ADDR" {
			return "127.0.0.1:0"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("loopback pprof start: %v", err)
	}
	addr := srv.Addr()
	resp, err := http.Get("http://" + addr + "/debug/pprof/goroutine?debug=1")
	if err != nil {
		srv.Close()
		t.Fatalf("GET pprof: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		srv.Close()
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("close pprof: %v", err)
	}
}

func TestPprofEnvDoesNotBreakShortLivedSubcommands(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("MOCHY_PPROF_ADDR", ln.Addr().String())
	t.Setenv("MOCHY_HOME", t.TempDir())
	_ = captureStdout(t)

	for _, args := range [][]string{{"version"}, {"help"}, {"-h"}, {"status"}} {
		if code := runCLI(context.Background(), args); code != 0 {
			t.Fatalf("runCLI(%v) with bound MOCHY_PPROF_ADDR = %d, want 0", args, code)
		}
	}
	// Long-lived daemon subcommand must still fail when MOCHY_PPROF_ADDR is bound.
	if err := runCmd(context.Background(), runOptions{workDir: t.TempDir(), allowRoot: true}); err == nil || !strings.Contains(err.Error(), "MOCHY_PPROF_ADDR") {
		t.Fatalf("runCmd with bound MOCHY_PPROF_ADDR = %v, want MOCHY_PPROF_ADDR error", err)
	}
}
