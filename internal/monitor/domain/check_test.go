package domain_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/monitor/domain"
)

func output(chunks ...string) *domain.Output {
	var o domain.Output
	for _, c := range chunks {
		o.Add([]byte(c))
	}
	return &o
}

func exited(code int) *execenv.Exit { return &execenv.Exit{Code: code} }

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestClassify(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	for name, c := range map[string]struct {
		check   domain.Check
		last    string
		verdict domain.Verdict
		exit    int // -1: no exit code
		says    string
	}{
		"exit 0, empty output: quiet":            {check: domain.Check{Exit: exited(0), Output: output()}, verdict: domain.Quiet, exit: -1},
		"exit 1, empty output: quiet":            {check: domain.Check{Exit: exited(1), Output: output()}, verdict: domain.Quiet, exit: -1},
		"no output read at all: quiet":           {check: domain.Check{Exit: exited(0)}, verdict: domain.Quiet, exit: -1},
		"only a newline: quiet":                  {check: domain.Check{Exit: exited(0), Output: output("\n")}, verdict: domain.Quiet, exit: -1},
		"every ASCII space across chunks: quiet": {check: domain.Check{Exit: exited(0), Output: output(" \t", "\r\n", "\v\f")}, verdict: domain.Quiet, exit: -1},
		"output with exit 0: event":              {check: domain.Check{Exit: exited(0), Output: output("ok\n")}, verdict: domain.Event, exit: 0},
		"output with exit 1: event":              {check: domain.Check{Exit: exited(1), Output: output("failed\n")}, verdict: domain.Event, exit: 1},
		"a non-breaking space is output":         {check: domain.Check{Exit: exited(0), Output: output(" ")}, verdict: domain.Event, exit: 0},
		"escape codes alone are output":          {check: domain.Check{Exit: exited(0), Output: output("\x1b[0m")}, verdict: domain.Event, exit: 0},
		"same output as the last event: repeat": {check: domain.Check{Exit: exited(0), Output: output("fa", "iled\n")}, last: hashOf("failed\n"),
			verdict: domain.Repeat, exit: -1},
		"exit 126: error": {check: domain.Check{Exit: exited(126), Output: output("denied")}, verdict: domain.Failed, exit: -1, says: "126"},
		"exit 127: error": {check: domain.Check{Exit: exited(127), Output: output("sh: gh: not found")}, verdict: domain.Failed, exit: -1, says: "not found"},
		"killed by a signal: error": {check: domain.Check{Exit: &execenv.Exit{Code: -1, Signal: "TERM"}, Output: output("partial")},
			verdict: domain.Failed, exit: -1, says: "no loop, sleep or --watch"},
		"timed out: error": {check: domain.Check{TimedOut: true, Output: output("partial")}, verdict: domain.Failed, exit: -1,
			says: "no loop, sleep or --watch"},
		"lost: error":            {check: domain.Check{Exit: &execenv.Exit{Code: -1, Lost: true}}, verdict: domain.Failed, exit: -1, says: "lost"},
		"aborted: error":         {check: domain.Check{Exit: &execenv.Exit{Code: -1, Aborted: true}}, verdict: domain.Failed, exit: -1, says: "before it started"},
		"no exit status: error":  {check: domain.Check{Output: output("x")}, verdict: domain.Failed, exit: -1, says: "lost"},
		"2 MiB of output: error": {check: domain.Check{Output: output(big)}, verdict: domain.Failed, exit: -1, says: "1048576"},
		"1 MiB exactly is read":  {check: domain.Check{Exit: exited(0), Output: output(strings.Repeat("y", 1<<20))}, verdict: domain.Event, exit: 0},
		"start failed: error": {check: domain.Check{Started: true, Fault: domain.StartFailed, Detail: "no shell"}, verdict: domain.Failed, exit: -1,
			says: "could not be started: no shell"},
		"unreachable: an environment error": {check: domain.Check{Started: true, Fault: domain.Unreachable}, verdict: domain.Failed, exit: -1,
			says: "command itself may be fine"},
		"read failed: error": {check: domain.Check{Started: true, Fault: domain.ReadFailed, Detail: "not found"}, verdict: domain.Failed, exit: -1,
			says: "could not be read: not found"},
		"offline: not an error":        {check: domain.Check{Started: true, Offline: true}, verdict: domain.Offline, exit: -1},
		"offline wins over a time out": {check: domain.Check{Offline: true, TimedOut: true}, verdict: domain.Offline, exit: -1},
		"gone":                         {check: domain.Check{Started: true, Gone: true}, verdict: domain.Gone, exit: -1},
	} {
		t.Run(name, func(t *testing.T) {
			o := domain.Classify(c.check, c.last)
			if o.Verdict != c.verdict {
				t.Fatalf("verdict %v, want %v (%+v)", o.Verdict, c.verdict, o)
			}
			if o.Started != c.check.Started {
				t.Fatalf("started %v", o.Started)
			}
			if (o.Exit == nil) != (c.exit == -1) || o.Exit != nil && *o.Exit != c.exit {
				t.Fatalf("exit %v, want %d", o.Exit, c.exit)
			}
			if !strings.Contains(o.Error, c.says) || (c.says == "") != (o.Error == "") {
				t.Fatalf("error %q, want one saying %q", o.Error, c.says)
			}
			if c.verdict == domain.Event && (o.Hash == "" || o.Hash == c.last) {
				t.Fatalf("event hash %q", o.Hash)
			}
			if c.verdict != domain.Event && (o.Hash != "" || o.Output != "") {
				t.Fatalf("a %v carries hash %q output %q", o.Verdict, o.Hash, o.Output)
			}
		})
	}
}

func TestEventCarriesTheNormalizedTail(t *testing.T) {
	o := domain.Classify(domain.Check{Exit: exited(2), Output: output("\x1b[31mred\x1b[0m\r\n", "done\r\n")}, "")
	if o.Verdict != domain.Event || o.Output != "red\ndone\n" || *o.Exit != 2 {
		t.Fatalf("event %+v", o)
	}
	if o.Hash != hashOf("\x1b[31mred\x1b[0m\r\ndone\r\n") {
		t.Fatalf("hash %s is not of the raw bytes", o.Hash)
	}
}

func TestOutputTail(t *testing.T) {
	line := strings.Repeat("监", 100) + "\n" // 301 bytes
	whole := strings.Repeat(line, 200)      // 60 KiB
	for name, chunks := range map[string][]string{
		"one chunk":       {whole},
		"many chunks":     splitEvery(whole, 1000),
		"odd byte chunks": splitEvery(whole, 7),
	} {
		t.Run(name, func(t *testing.T) {
			tail := output(chunks...).Tail()
			if len(tail) > domain.TailBytes || !utf8.ValidString(tail) || !strings.HasSuffix(whole, tail) {
				t.Fatalf("tail of %d bytes, valid %v", len(tail), utf8.ValidString(tail))
			}
			if !strings.HasPrefix(tail, "监") || len(tail) < domain.TailBytes-len(line) {
				t.Fatalf("tail does not start at a line within one line of the limit: %d bytes", len(tail))
			}
		})
	}
	if got := output("short\n").Tail(); got != "short\n" {
		t.Fatalf("short tail %q", got)
	}
	var none *domain.Output
	if none.Tail() != "" || !none.Blank() || none.Over() || none.Hash() != hashOf("") {
		t.Fatal("a nil output is not empty")
	}
}

func TestOutputHashIsOfAllBytes(t *testing.T) {
	whole := strings.Repeat("abcdefgh", 300<<10/8)
	if got := output(splitEvery(whole, 4096)...).Hash(); got != hashOf(whole) {
		t.Fatal("hash differs from the raw output's")
	}
}

func splitEvery(s string, n int) []string {
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	return append(out, s)
}
