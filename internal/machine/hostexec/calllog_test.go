//go:build darwin || linux || windows

package hostexec_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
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
	return newLoggedHostLevel(t, logCalls, slog.LevelInfo)
}

func newLoggedHostLevel(t *testing.T, logCalls bool, level slog.Level) (*host, *syncBuffer) {
	t.Helper()
	buf := &syncBuffer{}
	x, err := hostexec.New(hostexec.Config{Dir: t.TempDir(), BootID: "b1", Shell: testShell(),
		Log: slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: level})), LogCalls: logCalls})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: t.TempDir()}
	x.Attach(1, proto.Current, h.sink.send)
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
	// Plumbing calls (resolve, stat, readdir) stay at DEBUG unless they fail.
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: "."}, nil)
	h.ok(hostexec.OpFSReadDir, hostexec.PathReq{World: w, Path: "."}, nil)
	h.ok(hostexec.OpFSWalk, hostexec.WalkReq{World: w, Path: "."}, nil)
	walkLine := logLine(t, buf, "walk")
	if !strings.Contains(walkLine, "level=INFO") || !strings.Contains(walkLine, "args=.") {
		t.Errorf("walk line %q: want INFO with args=.", walkLine)
	}

	h.exec(hostexec.ExecReq{World: w, Script: "echo hi"}, 20*time.Second)
	line := logLine(t, buf, "run")
	for _, want := range []string{"level=INFO", `args="echo hi"`, "dur="} {
		if !strings.Contains(line, want) {
			t.Errorf("exec line %q lacks %q", line, want)
		}
	}

	h.refused(hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "missing.txt", Max: 10})
	line = logLine(t, buf, "read")
	for _, want := range []string{"level=WARN", "args=missing.txt", `err="` + hostexec.CodeNotExist} {
		if !strings.Contains(line, want) {
			t.Errorf("refused read line %q lacks %q", line, want)
		}
	}

	// Routine existence probe (stat -> not_exist) stays at DEBUG, while a real
	// plumbing refusal (e.g. stat on a missing world) elevates to WARN.
	h.refused(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "missing.txt"})
	h.refused(hostexec.OpFSStat, hostexec.PathReq{World: hostexec.World{Key: "gone", Inc: "0"}, Path: "."})
	statLine := logLine(t, buf, "stat")
	if !strings.Contains(statLine, "level=WARN") || !strings.Contains(statLine, hostexec.CodeWorldGone) {
		t.Errorf("refused stat line %q: want WARN with %s", statLine, hostexec.CodeWorldGone)
	}

	// Typed input may be a password: only its size is logged.
	h.refused(hostexec.OpProcessInput, hostexec.InputReq{World: w, Key: "nokey", Data: []byte("hunter2")})
	line = logLine(t, buf, "input")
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
		if strings.Contains(l, "msg=resolve ") || strings.Contains(l, "msg=readdir ") {
			t.Errorf("successful plumbing was logged at INFO: %q", l)
		}
		if strings.Contains(l, "msg=stat ") && strings.Contains(l, "args=missing.txt") {
			t.Errorf("routine stat not_exist probe was logged at INFO/WARN: %q", l)
		}
	}
}

func TestLogCallsVerboseShowsPlumbing(t *testing.T) {
	h, buf := newLoggedHostLevel(t, true, slog.LevelDebug)
	w, _ := h.world()
	h.ok(hostexec.OpFSResolve, hostexec.PathReq{World: w, Path: "."}, nil)
	got := logLine(t, buf, "resolve")
	if !strings.Contains(got, "level=DEBUG") {
		t.Errorf("resolve line %q: want DEBUG", got)
	}
	h.refused(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "missing.txt"})
	statLine := logLine(t, buf, "stat")
	if !strings.Contains(statLine, "level=DEBUG") || !strings.Contains(statLine, hostexec.CodeNotExist) {
		t.Errorf("verbose stat not_exist line %q: want DEBUG with %s", statLine, hostexec.CodeNotExist)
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
	got := logLine(t, buf, "relay")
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
		if strings.Contains(l, "msg=run ") || strings.Contains(l, "msg=read ") ||
			strings.Contains(l, "msg="+hostexec.OpExecRun) || strings.Contains(l, "msg="+hostexec.OpFSRead) {
			t.Errorf("logged without LogCalls: %q", l)
		}
	}
}

func TestLogCallsFSPutLevelsAndArgs(t *testing.T) {
	h, buf := newLoggedHostLevel(t, true, slog.LevelDebug)
	w, _ := h.world()

	// Raw binary bytes after '\n' are invalid JSON; calllog must never decode them.
	rawSecret := []byte("\xff\xfeSECRET_RAW_PAYLOAD")
	h.putOK(hostexec.FSPutHead{
		World: w, Root: "dir",
		Segs: []hostexec.FSPutSeg{
			{Path: "dir/a.txt", Off: 0, Len: int64(len(rawSecret))},
		},
	}, rawSecret)
	testkit.Eventually(t, "single-seg info write log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=write ") && strings.Contains(l, "level=INFO") && strings.Contains(l, "args=dir/a.txt") {
				return true
			}
		}
		return false
	})

	// Multi-segment write logs "<root> (N files)" at INFO.
	h.putOK(hostexec.FSPutHead{
		World: w, Root: "batch",
		Segs: []hostexec.FSPutSeg{
			{Path: "batch/1.txt", Off: 0, Len: 1},
			{Path: "batch/2.txt", Off: 0, Len: 1},
		},
	}, []byte("ab"))
	testkit.Eventually(t, "multi-seg info write log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=write ") && strings.Contains(l, "level=INFO") && strings.Contains(l, `args="batch (2 files)"`) {
				return true
			}
		}
		return false
	})

	// Empty-segment write logs root at INFO.
	h.putOK(hostexec.FSPutHead{World: w, Root: "emptydir"}, nil)
	testkit.Eventually(t, "empty-seg info write log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=write ") && strings.Contains(l, "level=INFO") && strings.Contains(l, "args=emptydir") {
				return true
			}
		}
		return false
	})

	// Continuation chunk (single segment with Off > 0) logs at DEBUG.
	h.putOK(hostexec.FSPutHead{
		World: w, Root: "dir",
		Segs: []hostexec.FSPutSeg{
			{Path: "dir/a.txt", Off: int64(len(rawSecret)), Len: 3},
		},
	}, []byte("end"))
	testkit.Eventually(t, "continuation debug write log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=write ") && strings.Contains(l, "level=DEBUG") && strings.Contains(l, "args=dir/a.txt") {
				return true
			}
		}
		return false
	})

	for _, l := range buf.lines() {
		if strings.Contains(l, "SECRET_RAW_PAYLOAD") {
			t.Fatalf("fs.put log leaked raw payload: %q", l)
		}
	}
}

func TestLogCallsFSGetVerbAndArgs(t *testing.T) {
	h, buf := newLoggedHost(t, true)
	w, root := h.world()
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	end, _ := h.getRaw(hostexec.FSGetReq{World: w, Paths: []string{"a.txt"}})
	if end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("single fs.get end = %+v", end)
	}
	testkit.Eventually(t, "single-path fs.get log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=read ") && strings.Contains(l, "level=INFO") && strings.Contains(l, "args=a.txt") {
				return true
			}
		}
		return false
	})

	end, _ = h.getRaw(hostexec.FSGetReq{World: w, Paths: []string{"a.txt", "b.txt", "c.txt"}})
	if end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("multi-path fs.get end = %+v", end)
	}
	testkit.Eventually(t, "multi-path fs.get log", testkit.Patience, func() bool {
		for _, l := range buf.lines() {
			if strings.Contains(l, "msg=read ") && strings.Contains(l, "level=INFO") && strings.Contains(l, `args="a.txt (+2)"`) {
				return true
			}
		}
		return false
	})
}
