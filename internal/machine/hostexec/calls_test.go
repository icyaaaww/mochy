//go:build darwin || linux

package hostexec_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/hostexec"
	"github.com/mochyai/mochy/internal/machine/proto"
	"github.com/mochyai/mochy/internal/testkit"
)

func TestCallDedupesOnID(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, root := h.world()
	req := hostexec.StartReq{World: w, Key: "k1", Argv: []string{"sh", "-c", "echo ran >> count"}}
	id := callID()
	h.call(id, hostexec.OpProcessStart, req, 10*time.Second)
	// The same ID again (a retried call) starts nothing, even with a new key.
	req.Key = "k2"
	b, _ := json.Marshal(req)
	h.x.Call(proto.Call{ID: id, Kind: hostexec.OpProcessStart, Payload: b, Epoch: 1, TimeoutMS: 10000})
	h.readOut(w, "k1")
	if code := h.refused(hostexec.OpProcessRead, hostexec.ProcReadReq{World: w, Key: "k2", Max: 1}); code != hostexec.CodeNoKey {
		t.Fatalf("second call ran: read k2 = %s", code)
	}
	if n := fileLines(t, filepath.Join(root, "count")); n != 1 {
		t.Fatalf("ran %d times, want 1", n)
	}
	if n := len(h.sink.of(id)); n != 1 {
		t.Fatalf("call body sent %d times, want 1", n)
	}
}

func TestCallEnds(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, _ := h.world()
	h.ok(hostexec.OpProcessStart, hostexec.StartReq{World: w, Key: "sleeper", Argv: []string{"sleep", "30"}}, nil)
	t.Cleanup(func() { h.ok(hostexec.OpProcessKill, hostexec.KillReq{World: w, Key: "sleeper"}, nil) })
	wait, _ := json.Marshal(hostexec.ProcWaitReq{World: w, Key: "sleeper", WaitMS: 20000})
	for _, tc := range []struct {
		name    string
		kind    string
		payload []byte
		cancel  bool
		want    proto.Outcome
	}{
		{"timeout is enforced", hostexec.OpProcessWait, wait, false, proto.OutcomeTimedOut},
		{"cancel stops the call", hostexec.OpProcessWait, wait, true, proto.OutcomeCancelled},
		{"unknown op fails", "fs.chmod", []byte(`{}`), false, proto.OutcomeFailed},
		{"bad payload fails", hostexec.OpFSStat, []byte(`[`), false, proto.OutcomeFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := callID()
			h.x.Call(proto.Call{ID: id, Kind: tc.kind, Payload: tc.payload, Epoch: 1, TimeoutMS: 300})
			if tc.cancel {
				h.x.Cancel(id)
			}
			if end, _ := h.result(id); end.Outcome != tc.want {
				t.Fatalf("End = %+v, want %s", end, tc.want)
			}
		})
	}
}

func TestExecRunKillsTreeOnTimeout(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, root := h.world()
	req := hostexec.ExecReq{World: w, Argv: []string{"sh", "-c", "sleep 60 & echo $! > bg; sleep 60"}}
	end, _ := h.call(callID(), hostexec.OpExecRun, req, time.Second)
	if end.Outcome != proto.OutcomeTimedOut {
		t.Fatalf("End = %+v, want timed out", end)
	}
	b, _ := os.ReadFile(filepath.Join(root, "bg"))
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("bg pid %q: %v", b, err)
	}
	testkit.Eventually(t, "the background child to die with its cancelled call", testkit.Patience, func() bool { return syscall.Kill(pid, 0) != nil })
	var res hostexec.ExecRes
	h.ok(hostexec.OpExecRun, hostexec.ExecReq{World: w, Argv: []string{"sh", "-c", "echo hi; exit 4"}}, &res)
	if string(res.Output) != "hi\n" || res.Exit.Code != 4 {
		t.Fatalf("exec = %q %+v", res.Output, res.Exit)
	}
}

func TestUnackedChunksResendOnAttach(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, _ := h.world()
	h.x.Detach(1)
	id := callID()
	b, _ := json.Marshal(hostexec.PathReq{World: w, Path: "."})
	h.x.Call(proto.Call{ID: id, Kind: hostexec.OpFSStat, Payload: b, Epoch: 1, TimeoutMS: 5000})
	testkit.Eventually(t, "detached call ended", testkit.Patience, func() bool { return h.x.CallEndedForTest(id) })
	if n := len(h.sink.of(id)); n != 0 {
		t.Fatalf("sent %d chunks while detached", n)
	}
	h.x.Attach(2, proto.Current, h.sink.send)
	cs := h.sink.ended(t, id)
	if cs[0].Epoch != 2 {
		t.Fatalf("resent under epoch %d, want 2", cs[0].Epoch)
	}
	h.x.Ack(1, proto.Ack{ID: id, Drop: true}) // a superseded connection's ack changes nothing
	still := newSink()
	h.x.Attach(2, proto.Current, still.send)
	if n := len(still.of(id)); n != len(cs) {
		t.Fatalf("after a stale ack %d chunks resent, want %d", n, len(cs))
	}
	h.x.Ack(2, proto.Ack{ID: id, Seq: cs[len(cs)-1].Seq})
	again := newSink()
	h.x.Attach(3, proto.Current, again.send)
	if n := len(again.of(id)); n != 0 {
		t.Fatalf("acked chunks resent: %d", n)
	}
	h.x.Detach(2) // a stale epoch leaves the newer connection attached
	h.sink = again
	h.ok(hostexec.OpFSStat, hostexec.PathReq{World: w, Path: "."}, nil)
}

func TestReplySizes(t *testing.T) {
	h := newHost(t, t.TempDir(), "boot-1")
	w, _ := h.world()
	data := []byte(strings.Repeat("0123456789abcdef", 300<<10/16))
	h.ok(hostexec.OpFSWrite, hostexec.FSWriteReq{World: w, Path: "big", Data: data}, nil)
	// A read is capped so its reply is one chunk; the caller reads on.
	id := callID()
	end, r := h.call(id, hostexec.OpFSRead, hostexec.FSReadReq{World: w, Path: "big", Max: 1 << 20}, 10*time.Second)
	var res hostexec.FSReadRes
	if err := json.Unmarshal(r.Result, &res); err != nil || end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("read: %v %+v", err, end)
	}
	if len(res.Data) != 128<<10 || string(res.Data) != string(data[:len(res.Data)]) || len(h.sink.of(id)) != 1 {
		t.Fatalf("read %d bytes in %d chunks, want 128 KiB in 1", len(res.Data), len(h.sink.of(id)))
	}
	// A larger reply (exec output) is split into seq-ordered chunks.
	id = callID()
	end, r = h.call(id, hostexec.OpExecRun, hostexec.ExecReq{World: w, Argv: []string{"cat", "big"}}, 10*time.Second)
	var ex hostexec.ExecRes
	if err := json.Unmarshal(r.Result, &ex); err != nil || end.Outcome != proto.OutcomeCompleted {
		t.Fatalf("exec: %v %+v", err, end)
	}
	if string(ex.Output) != string(data) || len(h.sink.of(id)) < 2 {
		t.Fatalf("exec output %d bytes in %d chunks", len(ex.Output), len(h.sink.of(id)))
	}
}

func fileLines(t *testing.T, path string) int {
	t.Helper()
	b, _ := os.ReadFile(path)
	n := 0
	for _, c := range b {
		if c == '\n' {
			n++
		}
	}
	return n
}
