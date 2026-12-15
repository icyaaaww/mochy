//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// gated waits for a file in its work dir between its phases.
const gated = `echo x >> starts; echo $$ > long.pid; echo phase-one
while [ ! -e go ]; do sleep 0.05; done
echo phase-two; touch printed
printf 'name? '; read -r name; echo "hello $name"; exit 7`

const sleeper = `echo $$ > sleep.pid; while :; do sleep 1; done`

// machineRig is two servers on one PostgreSQL database with user machines
// on, and a paired computer connected to the first through its proxy.
type machineRig struct {
	t      *testing.T
	dir    string
	flags  []string // server flags beyond the machines config, for A and B
	a, b   *proc
	up     *fakeoai.Server
	preset string
	pc     *computer
}

func newMachineRig(t *testing.T, flags ...string) *machineRig {
	t.Helper()
	return newMachineRigOn(t, pgEngine, flags...)
}

// newMachineRigOn is newMachineRig on eng's database. On SQLite only one
// server runs at a time: its restart is restartInPlace.
func newMachineRigOn(t *testing.T, eng engine, flags ...string) *machineRig {
	t.Helper()
	if !supported() {
		t.Skip("the mochy client runs commands on darwin and linux only")
	}
	dsn, dir := eng.dsn(t), t.TempDir()
	r := &machineRig{t: t, dir: dir, flags: flags, up: fakeoai.New(t)}
	r.a = startServer(t, "A", dsn, filepath.Join(dir, "a"), r.serverFlags()...)
	r.preset = r.a.configure(r.up, "shell")
	r.pc = pairComputer(t, r.a)
	r.pc.start()
	eventually(t, "the computer online on A", func() bool { return r.a.online(r.pc.id) })
	return r
}

// serverFlags are the flags of every server of the rig.
func (r *machineRig) serverFlags() []string {
	return append(machinesConfig(r.t, 120), r.flags...)
}

// startOnA runs one turn on A that mounts the computer and starts cmds in
// the background, and returns the branch and each command's task id. later
// are the replies after the turn's: the wake runs of the commands' ends.
func (r *machineRig) startOnA(later []fakeoai.Reply, cmds ...string) (string, []string) {
	t := r.t
	t.Helper()
	gate := fakeoai.NewGate()
	var calls []fakeoai.ToolCall
	for i, c := range cmds {
		args := map[string]any{"cmd": c, "shell": "/bin/sh", "yield_time_ms": 1000}
		if strings.Contains(c, "read -r") {
			args["tty"] = true // it takes input
		}
		calls = append(calls, fakeoai.ToolCall{ID: "call_" + string(rune('a'+i)), Name: "exec_command", Arguments: jsonArgs(args)})
	}
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: calls}, fakeoai.Text("started"))
	r.up.Enqueue(later...)
	adm := r.a.newTree(r.preset, "go")
	st := r.a.follow(adm, "")
	reached(t, gate)
	gate.Release()
	if es := st.toEnd(t); text(es) != "started" {
		t.Fatalf("first turn = %q after %s", text(es), types(es))
	}
	ids := make([]string, len(cmds))
	eventually(t, "the commands in the background", func() bool {
		ts := r.a.tasks(adm.Branch)
		for i := range cmds {
			x := ts["call_"+string(rune('a'+i))]
			if x.Status != "running" {
				return false
			}
			ids[i] = x.ID
		}
		return true
	})
	return adm.Branch, ids
}

// replace starts B on A's database and drains A: the planned restart.
func (r *machineRig) replace() {
	r.t.Helper()
	r.b = startServer(r.t, "B", r.a.dsn, filepath.Join(r.dir, "b"), r.serverFlags()...)
	r.a.terminate()
}

// bootB starts B on A's database ahead of the restart, so that A's drain
// begins at a known point instead of after B's boot.
func (r *machineRig) bootB() {
	r.t.Helper()
	r.b = startServer(r.t, "B", r.a.dsn, filepath.Join(r.dir, "b"), r.serverFlags()...)
}

// handOver is the restart with the computer connected: it goes over to B,
// and its commands keep running. B is started unless bootB already did.
func (r *machineRig) handOver() {
	r.t.Helper()
	if r.b == nil {
		r.bootB()
	}
	r.pc.proxy.online(r.b.addr())
	r.a.terminate()
	eventually(r.t, "the computer online on B", func() bool { return r.b.online(r.pc.id) })
}

// restartInPlace is the restart of a single server: A stops, then B
// starts on its database and the computer connects to B.
func (r *machineRig) restartInPlace() {
	r.t.Helper()
	r.a.terminate()
	r.b = startServer(r.t, "B", r.a.dsn, filepath.Join(r.dir, "b"), r.serverFlags()...)
	r.pc.proxy.online(r.b.addr())
	eventually(r.t, "the computer online on B", func() bool { return r.b.online(r.pc.id) })
}

func (r *machineRig) noticeWith(s string) bool {
	for _, q := range r.up.Requests() {
		if strings.Contains(string(q.Body), s) {
			return true
		}
	}
	return false
}

// DS9/F, port of TestPlannedRestartHandsMachineCommandsOver: A drains with
// two commands in the background on the computer; the computer moves to
// B, which takes them over without stopping them. Output printed while no
// server read it arrives, stdin written on B reaches the command, its exit
// code is the command's, and TaskStop on B stops the other one. Each
// command started once.
func TestPlannedRestartHandsMachineCommandsOver(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	branch, ids := r.startOnA(nil, gated, sleeper)
	r.handOver()
	if !r.pc.alive("long.pid") || !r.pc.alive("sleep.pid") {
		t.Fatal("the hand-over stopped a command")
	}
	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "phase two printed", func() bool { _, err := os.Stat(r.pc.path("printed")); return err == nil })
	r.up.Enqueue(
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_in", Name: "write_stdin",
			Arguments: jsonArgs(map[string]any{"session_id": ids[0], "chars": "bob\n", "yield_time_ms": 10000})}}},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_stop", Name: "TaskStop", Arguments: jsonArgs(map[string]any{"task_id": ids[1]})}}},
		fakeoai.Text("done"))
	// The command's prompt wakes the conversation too: whichever run takes
	// the scripted replies, they run on B.
	for range 20 {
		r.up.Enqueue(fakeoai.Text("noted"))
	}
	r.b.send(branch, r.preset, "go2")
	eventually(t, "the turn on B", func() bool { return r.noticeWith("hello bob") && r.noticeWith("Process exited with code 7") })
	if !r.noticeWith("hello bob") || !r.noticeWith("Process exited with code 7") || !r.noticeWith("phase-two") {
		t.Fatal("write_stdin on B lacks the command's input, output or exit")
	}
	eventually(t, "the stopped command gone", func() bool { return !r.pc.alive("sleep.pid") })
	eventually(t, "the stopped task cancelled", func() bool { return r.b.tasks(branch)["call_b"].Status == "cancelled" })
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the long command started %d times", strings.Count(string(starts), "x"))
	}
}

// DS9/F port of TestPlannedRestartCommandExitsBeforeTakeover: a
// handed-over command that exits before B reads it is found exited, and
// its exit code is delivered.
func TestPlannedRestartCommandExitsBeforeTakeover(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	branch, _ := r.startOnA([]fakeoai.Reply{fakeoai.Text("noted"), fakeoai.Text("noted")}, `echo $$ > gated.pid; while [ ! -e go ]; do sleep 0.05; done; echo bye; exit 5`)
	r.pc.proxy.offline() // no server reads it while it ends
	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command exited", func() bool { return !r.pc.alive("gated.pid") })
	r.handOver()
	eventually(t, "the task ended", func() bool { return r.b.tasks(branch)["call_a"].Status == "failed" })
	eventually(t, "its exit notified", func() bool { return r.noticeWith("Process exited with code 5") && r.noticeWith("bye") })
}

// DS9/F port of TestPlannedRestartStopWhileQueuedStopsTheCommand:
// a command stopped while it moves from A to B stops on the computer, and
// its task ends cancelled.
func TestPlannedRestartStopWhileQueuedStopsTheCommand(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	branch, ids := r.startOnA([]fakeoai.Reply{fakeoai.Text("noted")}, sleeper)
	r.pc.proxy.offline()
	r.replace()
	r.b.cancelTask(branch, ids[0])
	eventually(t, "the task cancelled", func() bool { return r.b.tasks(branch)["call_a"].Status == "cancelled" })
	r.pc.proxy.online(r.b.addr())
	eventually(t, "the command stopped", func() bool { return !r.pc.alive("sleep.pid") })
}

// §3.4, port of TestStopWhileOfflineStopsTheCommandOnReconnect: TaskStop
// while the computer is offline cannot reach the command, but the task
// ends. Once the computer reconnects, the command is stopped and the
// client frees its record.
func TestStopWhileOfflineStopsTheCommandOnReconnect(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	branch, ids := r.startOnA([]fakeoai.Reply{fakeoai.Text("noted")}, sleeper)
	if n := r.pc.records(); n != 1 {
		t.Fatalf("%d records for one command", n)
	}
	r.pc.proxy.offline()
	eventually(t, "the computer offline", func() bool { return !r.a.online(r.pc.id) })
	r.a.cancelTask(branch, ids[0])
	eventually(t, "the task ended", func() bool { return r.a.tasks(branch)["call_a"].Status == "cancelled" })
	// The client has met the offline network since the cancel, and the
	// command still runs: nothing reached it.
	dropped := strings.Count(r.pc.logs(), "disconnected; reconnecting")
	eventually(t, "the client retrying while offline", func() bool {
		return strings.Count(r.pc.logs(), "disconnected; reconnecting") > dropped
	})
	if !r.pc.alive("sleep.pid") {
		t.Fatal("the command stopped while its computer was offline")
	}
	r.pc.proxy.online(r.a.addr())
	eventually(t, "the computer back online", func() bool { return r.a.online(r.pc.id) })
	eventually(t, "the command stopped", func() bool { return !r.pc.alive("sleep.pid") })
	eventually(t, "its record deleted", func() bool { return r.pc.records() == 0 })
	eventually(t, "the client logged it", func() bool {
		return strings.Contains(r.pc.logs(), `msg="stopped a command the server gave up on" process=`+ids[0])
	})
}

// DS9/F, port of TestPlannedRestartCommandGoneIsInterrupted: the client
// stopped (Ctrl-C stops its commands) while the command moved; the next
// client knows it ended, and B ends the task failed with the stop's exit.
// The old system said "interrupted": its client lost the command's record.
func TestPlannedRestartCommandGoneAfterTheClientStopped(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	branch, _ := r.startOnA([]fakeoai.Reply{fakeoai.Text("noted"), fakeoai.Text("noted")}, sleeper)
	r.pc.proxy.offline()
	r.pc.stop()
	if r.pc.alive("sleep.pid") {
		t.Fatal("the command outlived its client")
	}
	r.replace()
	r.pc.proxy.online(r.b.addr())
	r.pc.start()
	eventually(t, "the task ended", func() bool { return r.b.tasks(branch)["call_a"].Status == "failed" })
	// The stop's TERM (143), or its KILL past the grace on a loaded host.
	eventually(t, "the notice of the stop's exit", func() bool {
		return r.noticeWith("Process exited with code 143") || r.noticeWith("Process exited with code 137")
	})
}

// toolResults are the tool messages of an upstream request body, by call id.
func toolResults(t *testing.T, body []byte) map[string]string {
	t.Helper()
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
			CallID  string `json:"tool_call_id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range req.Messages {
		if m.Role == "tool" {
			out[m.CallID] += m.Content
		}
	}
	return out
}

// resultOf is call's result in the last upstream request that holds one.
func (r *machineRig) resultOf(call string) string {
	reqs := r.up.Requests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if res, ok := toolResults(r.t, reqs[i].Body)[call]; ok {
			return res
		}
	}
	return ""
}

// lastBody is the body of the last upstream request.
func (r *machineRig) lastBody() string {
	reqs := r.up.Requests()
	if len(reqs) == 0 {
		return ""
	}
	return string(reqs[len(reqs)-1].Body)
}

// DS9/F, port of TestPlannedRestartReturnsOriginalUnconsumedProcessReceipt:
// A drains while a foreground exec_command on the computer waits for its
// command. The command is not started again; the run goes on on B, whose
// model reads the call's result once: the receipt naming the same session.
// The command's exit then reaches the model once, as its notice.
func TestPlannedRestartKeepsTheUnconsumedReceipt(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	r.bootB()
	const fg = `echo x >> starts; echo $$ > fg.pid; echo out-$((40+1))
while [ ! -e go ]; do sleep 0.05; done; echo out-$((40+2))`
	gate := fakeoai.NewGate()
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command",
			Arguments: jsonArgs(map[string]any{"cmd": fg, "shell": "/bin/sh", "yield_time_ms": 30000})}}})
	for range 6 {
		r.up.Enqueue(fakeoai.Text("noted"))
	}
	adm := r.a.newTree(r.preset, "go")
	reached(t, gate)
	gate.Release()
	eventually(t, "the foreground command running", func() bool { return r.pc.alive("fg.pid") })
	if _, listed := r.a.tasks(adm.Branch)["call_fg"]; listed {
		t.Fatal("the call left the foreground before the restart")
	}

	r.handOver() // A exits drained, not at the drain's deadline
	var receipt string
	eventually(t, "the model reads the call's result", func() bool {
		receipt = r.resultOf("call_fg")
		return receipt != ""
	})
	id := r.b.tasks(adm.Branch)["call_fg"].ID
	if id == "" || !strings.Contains(receipt, "Process running with session ID "+id) || !strings.Contains(receipt, "out-41") ||
		strings.Contains(receipt, "exited") {
		t.Fatalf("the call's result across the restart = %q, want the receipt of session %s with the output so far", receipt, id)
	}
	if !r.pc.alive("fg.pid") {
		t.Fatal("the restart stopped the command")
	}
	if r.noticeWith("Process exited") {
		t.Fatal("an exit was delivered before the command exited")
	}

	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command completed", func() bool { return r.b.tasks(adm.Branch)["call_fg"].Status == "completed" })
	var last string
	eventually(t, "its exit notified", func() bool {
		last = r.lastBody()
		return strings.Contains(last, "Process exited with code 0")
	})
	// The last request holds the whole conversation: the receipt and the
	// notice once each, and every line of the output in one of them.
	for _, s := range []string{"Process running with session ID " + id, "Process exited with code 0", "out-41", "out-42"} {
		if n := strings.Count(last, s); n != 1 {
			t.Fatalf("%q in the last request %d times, want once:\n%s", s, n, last)
		}
	}
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times", strings.Count(string(starts), "x"))
	}
}

// DS9/F, port of TestPlannedRestartDuringStdinPollKeepsCommandRunning: A
// drains while write_stdin polls a background command on the computer. The
// poll ends as its yield would and says the same session still runs; the
// run goes on on B, which reads the command on and delivers its exit once.
// Every line of output reaches the model once, across the receipt, the
// poll and the notice.
func TestPlannedRestartDuringStdinPollKeepsTheCommand(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	const polled = `echo $$ > polled.pid; echo out-$((10+1))
while [ ! -e mid ]; do sleep 0.05; done; echo out-$((10+2))
while [ ! -e go ]; do sleep 0.05; done; echo out-$((10+3)); exit 5`
	branch, ids := r.startOnA(nil, polled)
	r.bootB()
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_poll", Name: "write_stdin",
		Arguments: jsonArgs(map[string]any{"session_id": ids[0], "yield_time_ms": 300000})}}})
	for range 6 {
		r.up.Enqueue(fakeoai.Text("noted"))
	}
	sent := len(r.up.Requests())
	r.a.send(branch, r.preset, "poll")
	eventually(t, "the poll asked for", func() bool { return len(r.up.Requests()) > sent })
	if err := os.WriteFile(r.pc.path("mid"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	// A's drain begins after its probe delay, with the poll in its wait.
	r.handOver()
	var poll string
	eventually(t, "the model reads the poll's result", func() bool {
		poll = r.resultOf("call_poll")
		return poll != ""
	})
	if !strings.Contains(poll, "Process running with session ID "+ids[0]) || !strings.Contains(poll, "out-12") ||
		strings.Contains(poll, "exited") {
		t.Fatalf("write_stdin across the restart = %q, want session %s still running with what the poll read", poll, ids[0])
	}
	if !r.pc.alive("polled.pid") {
		t.Fatal("the restart stopped the command")
	}

	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command ended", func() bool { return r.b.tasks(branch)["call_a"].Status == "failed" })
	var last string
	eventually(t, "its exit notified", func() bool {
		last = r.lastBody()
		return strings.Contains(last, "Process exited with code 5")
	})
	for _, s := range []string{"Process exited with code 5", "out-11", "out-12", "out-13"} {
		if n := strings.Count(last, s); n != 1 {
			t.Fatalf("%q in the last request %d times, want once:\n%s", s, n, last)
		}
	}
}
