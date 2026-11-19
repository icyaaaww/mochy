//go:build darwin || linux || windows

package hostexec_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/testkit"
)

// syncBuffer is a log sink the calls' goroutines write while the test reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) lines() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Split(strings.TrimSpace(s.b.String()), "\n")
}

func newLoggedHost(t *testing.T, logCalls bool) (*host, *syncBuffer) {
	t.Helper()
	buf := &syncBuffer{}
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "b1", Shell: testShell(),
		Log: slog.New(slog.NewTextHandler(buf, nil)), LogCalls: logCalls})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: t.TempDir()}
	x.Attach(1, h.sink.send)
	return h, buf
}

// logLine waits for the line of op; the line is written just after the
// call's End is sent.
func logLine(t *testing.T, buf *syncBuffer, op string) string {
	t.Helper()
	var line string
	testkit.Eventually(t, "a log line for "+op, testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg="+op+" ") {
				line = l
				return true
			}
		}
		return false
	})
	return line
}

func TestLogCallsRecordsWhatRan(t *testing.T) {
	h, buf := newLoggedHost(t, true)
	w, _ := h.world()

	// A poll runs many times a command and gets no line.
	h.refused(hostexec.OpProcessRead, hostexec.ProcReadReq{World: w, Key: "nokey", Max: 10})
	h.exec(hostexec.ExecReq{World: w, Script: "echo hi"}, 20*time.Second)
	line := logLine(t, buf, hostexec.OpExecRun)
	for _, want := range []string{"level=INFO", `args="echo hi"`, "dur="} {
		if !strings.Contains(line, want) {
			t.Errorf("exec line %q lacks %q", line, want)
		}
	}

	h.refused(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "missing.txt", Max: 10})
	line = logLine(t, buf, hostexec.OpFSRead)
	for _, want := range []string{"level=WARN", "args=missing.txt", `err="` + hostexec.CodeNotExist} {
		if !strings.Contains(line, want) {
			t.Errorf("refused read line %q lacks %q", line, want)
		}
	}

	// Typed input may be a password: only its size is logged.
	h.refused(hostexec.OpProcessInput, hostexec.InputReq{World: w, Key: "nokey", Data: []byte("hunter2")})
	line = logLine(t, buf, hostexec.OpProcessInput)
	if !strings.Contains(line, `args="nokey (7 bytes)"`) || strings.Contains(line, "hunter2") {
		t.Errorf("input line %q: want its size, not its data", line)
	}

	long := "echo " + strings.Repeat("x", 300)
	h.exec(hostexec.ExecReq{World: w, Script: long}, 20*time.Second)
	testkit.Eventually(t, "the long command's line", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "xxx…") && !strings.Contains(l, strings.Repeat("x", 200)) {
				return true
			}
		}
		return false
	})

	for _, l := range buf.lines() {
		if strings.Contains(l, "msg="+hostexec.OpProcessRead+" ") {
			t.Errorf("a poll was logged: %q", l)
		}
	}
}

// A relayed request logs its method and URL; the query, the user info and
// the headers, where a provider carries its key, stay out.
func TestLogCallsRelayKeepsTheKeyOut(t *testing.T) {
	h, buf := newLoggedHost(t, true)
	line, err := json.Marshal(map[string]string{"method": "POST", "url": "http://user:pw@127.0.0.1:1/v1/models?key=sk-query"})
	if err != nil {
		t.Fatal(err)
	}
	h.x.Call(proto.Call{ID: "r1", Kind: hostexec.OpHTTPRelay, Payload: append(line, '\n'),
		Headers: map[string][]string{"Authorization": {"Bearer sk-header"}}, Epoch: 1, TimeoutMS: 5000})
	h.sink.ended(t, "r1")
	got := logLine(t, buf, hostexec.OpHTTPRelay)
	if !strings.Contains(got, `args="POST http://127.0.0.1:1/v1/models"`) || !strings.Contains(got, "level=WARN") {
		t.Errorf("relay line %q: want a warning naming POST and the bare URL", got)
	}
	for _, secret := range []string{"sk-query", "sk-header", "pw@"} {
		if strings.Contains(got, secret) {
			t.Errorf("relay line %q leaks %q", got, secret)
		}
	}
}

// The message reaches a terminal unescaped, so a kind the host does not know
// is logged as a value.
func TestLogCallsUnknownOpIsAValue(t *testing.T) {
	h, buf := newLoggedHost(t, true)
	h.x.Call(proto.Call{ID: "u1", Kind: "fs.read\x1b[2J\nforged", Payload: []byte("{}"), Epoch: 1, TimeoutMS: 5000})
	h.sink.ended(t, "u1")
	got := logLine(t, buf, `"unknown op"`)
	if !strings.Contains(got, `args="fs.read\x1b[2J\nforged"`) {
		t.Errorf("unknown op line %q: want the kind escaped as args", got)
	}
}

// Without LogCalls (the desktop, whose window shows every call) nothing is
// logged per call.
func TestLogCallsOff(t *testing.T) {
	h, buf := newLoggedHost(t, false)
	w, _ := h.world()
	h.exec(hostexec.ExecReq{World: w, Script: "echo hi"}, 20*time.Second)
	h.refused(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "missing.txt", Max: 10})
	for _, l := range buf.lines() {
		if strings.Contains(l, "msg="+hostexec.OpExecRun) || strings.Contains(l, "msg="+hostexec.OpFSRead) {
			t.Errorf("logged without LogCalls: %q", l)
		}
	}
}
