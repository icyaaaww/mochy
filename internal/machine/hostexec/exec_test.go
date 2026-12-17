//go:build darwin || linux

package hostexec_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/testkit"
)

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

// Port of TestExec_BackgroundChildHoldingPipesDoesNotHang: a child left in
// the background holding the output ends the call within the wait delay,
// and is swept with the group.
func TestExecBackgroundChildHoldingOutputDoesNotHang(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	// The child holds the output for 30s, longer than the call's 20s: only
	// the wait delay lets the call end Completed instead of TimedOut.
	end, res := h.exec(hostexec.ExecReq{World: w, Script: `(sleep 30; echo late) & echo $! > child.pid; echo done`}, 20*time.Second)
	if end.Outcome != proto.OutcomeCompleted || !strings.Contains(string(res.Output), "done") || res.Exit.Code != 0 {
		t.Fatalf("end %+v res %+v", end, res)
	}
	pid := pidIn(t, filepath.Join(root, "child.pid"))
	testkit.Eventually(t, "the background child to die with its call", testkit.Patience, func() bool { return !alive(pid) })
}

// Port of TestExec_RunsInOwnSession: the command leads a session of its
// own, so this host's terminal and its signals do not reach it.
func TestExecRunsInOwnSession(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	h2 := make(chan struct{})
	var sid, pid int
	go func() {
		defer close(h2)
		pid = pidIn(t, filepath.Join(root, "pid"))
		sid, _ = unix.Getsid(pid)
	}()
	end, _ := h.exec(hostexec.ExecReq{World: w, Script: `echo $$ > pid; sleep 1`}, 10*time.Second)
	<-h2
	if end.Outcome != proto.OutcomeCompleted || sid != pid {
		t.Fatalf("sid %d of pid %d (%+v): not a session leader", sid, pid, end)
	}
	if mine, _ := unix.Getsid(0); mine == sid {
		t.Fatal("the command is in this process's session")
	}
}

// Port of TestExec_Truncated and TestExec_TruncationIsUTF8Safe: output
// past the cap is dropped, marked, and never ends inside a character.
func TestExecTruncationIsUTF8Safe(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	// 3 MiB of a 3-byte character, so the 1 MiB cut lands inside one.
	end, res := h.exec(hostexec.ExecReq{World: w, Script: `awk 'BEGIN { for (i = 0; i < 1048576; i++) printf "\342\202\254" }'`}, 60*time.Second)
	if end.Outcome != proto.OutcomeCompleted || !res.Truncated {
		t.Fatalf("end %+v truncated %v (%d bytes)", end, res.Truncated, len(res.Output))
	}
	if len(res.Output) > 1<<20 || !utf8.Valid(res.Output) || len(res.Output) < 1<<20-utf8.UTFMax {
		t.Fatalf("%d bytes kept, valid UTF-8 %v", len(res.Output), utf8.Valid(res.Output))
	}
}

// 3 MB of output on a connection whose messages may be 1 MiB arrives cut,
// in chunks that each fit, and the call ends completed: the output is
// truncated, the connection is not dropped.
func TestExecLargeOutputFitsTheMessageLimit(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	id := callID()
	b, _ := json.Marshal(hostexec.ExecReq{World: w, Script: `awk 'BEGIN { for (i = 0; i < 3000000; i++) printf "\"" }'`})
	h.x.Call(proto.Call{ID: id, Kind: hostexec.OpExecRun, Payload: b, Epoch: 1, TimeoutMS: 60000})
	chunks := h.sink.ended(t, id)
	for _, ch := range chunks {
		m, err := proto.Marshal(proto.Message{Type: proto.TypeChunk, Chunk: &ch})
		if err != nil || len(m) > proto.MinMessageBytes {
			t.Fatalf("a chunk's message is %d bytes, over %d (%v)", len(m), proto.MinMessageBytes, err)
		}
	}
	end, rep := h.result(id)
	var res hostexec.ExecRes
	if end.Outcome != proto.OutcomeCompleted || json.Unmarshal(rep.Result, &res) != nil || !res.Truncated {
		t.Fatalf("end %+v truncated %v", end, res.Truncated)
	}
}

// Port of TestExec_SignalExitCode: a command killed by a signal reports it.
func TestExecSignalExit(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, _ := h.world()
	_, res := h.exec(hostexec.ExecReq{World: w, Script: `kill -TERM $$`}, 10*time.Second)
	if res.Exit.Signal != "TERM" {
		t.Fatalf("exit %+v", res.Exit)
	}
}

// Port of TestProcess_KillEscalatesPastTrappedTerm, for exec: a command
// that traps TERM is killed StopGrace after its call's timeout.
func TestExecCancelEscalatesPastTrappedTerm(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot")
	w, root := h.world()
	start := time.Now()
	end, _ := h.exec(hostexec.ExecReq{World: w, Script: `trap '' TERM; echo $$ > pid; while :; do sleep 0.05; done`}, 500*time.Millisecond)
	if end.Outcome != proto.OutcomeTimedOut {
		t.Fatalf("end %+v", end)
	}
	pid := pidIn(t, filepath.Join(root, "pid"))
	testkit.Eventually(t, "the command to die after TERM and the grace", testkit.Patience, func() bool { return !alive(pid) })
	if d := time.Since(start); d < hostexec.StopGrace {
		t.Fatalf("killed after %v: TERM was not given its grace", d)
	}
}

// Port of TestProcess_ExitKillsBackgroundChildrenAfterDrain and
// TestClient_ConcurrentDrainWaitsForProcessCleanup: Shutdown (the user's
// Ctrl-C) stops every command it started, the reads of them end with the
// exit, and it returns once the ends are acked.
func TestShutdownStopsCommandsAndReportsThem(t *testing.T) {
	dir := t.TempDir()
	x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot", Shell: "/bin/sh"})
	if err != nil {
		t.Fatal(err)
	}
	h := &host{t: t, x: x, sink: newSink(), dir: dir}
	// Every chunk is acked once sent, as a connected server's would be.
	x.Attach(1, proto.Current, func(ch proto.Chunk) {
		h.sink.send(ch)
		go x.Ack(1, proto.Ack{ID: ch.ID, Seq: ch.Seq})
	})
	w, root := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "p", Script: `echo $$ > pid; trap '' TERM; while :; do sleep 0.05; done`}, nil)
	pid := pidIn(t, filepath.Join(root, "pid"))
	read := callID()
	b, _ := json.Marshal(hostexec.ProcWaitReq{World: w, Key: "p", WaitMS: 30000})
	h.x.Call(proto.Call{ID: read, Kind: hostexec.OpProcessWait, Payload: b, Epoch: 1, TimeoutMS: 60000})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h.x.Shutdown(ctx)
	if ctx.Err() != nil {
		t.Fatal("Shutdown waited out its budget")
	}
	if end, _ := h.result(read); end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("the wait on the stopped command ended %+v", end)
	}
	if alive(pid) {
		t.Fatal("a command outlived Shutdown")
	}
	if len(h.x.Open()) != 0 {
		t.Fatalf("open after Shutdown %v", h.x.Open())
	}
}

// A release of a running command (a stop the server kept while this host
// was offline) is logged; one of a command that ended is not.
func TestReleaseOfRunningCommandIsLogged(t *testing.T) {
	var log bytes.Buffer
	dir := t.TempDir()
	x, err := hostexec.New(hostexec.Config{Dir: dir, BootID: "boot", Shell: "/bin/sh", Log: slog.New(slog.NewTextHandler(&log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Close)
	h := &host{t: t, x: x, sink: newSink(), dir: dir}
	x.Attach(1, proto.Current, h.sink.send)
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "sh-run", Argv: []string{"sleep", "30"}}, nil)
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "sh-done", Argv: []string{"true"}}, nil)
	h.readOut(w, "sh-done")
	h.ok(hostexec.OpProcessRelease, hostexec.KeyReq{World: w, Key: "sh-done"}, nil)
	h.ok(hostexec.OpProcessRelease, hostexec.KeyReq{World: w, Key: "sh-run"}, nil)
	if got := log.String(); !strings.Contains(got, `msg="stopped a command the server gave up on" process=sh-run`) || strings.Contains(got, "sh-done") {
		t.Fatalf("log %q", got)
	}
}
