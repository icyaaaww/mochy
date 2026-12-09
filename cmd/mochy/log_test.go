package main

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
