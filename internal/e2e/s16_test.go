//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// refusesAppend checks that p refuses a message to the deleted branch.
func refusesAppend(t *testing.T, r *machineRig, p *proc, branch string) {
	t.Helper()
	code, body := p.do(http.MethodPost, "/api/branches/"+branch+"/messages", message(r.preset, "anyone there"))
	if code != http.StatusNotFound {
		t.Fatalf("%s: a message to the deleted branch = %d, want 404: %s", p.name, code, body)
	}
}

// S16: the run on A waits for a foreground `sleep 600` on the user's
// computer, which A holds; the branch is deleted on B. The command dies,
// its record on the computer is freed, the run ends, and a message to the
// branch is refused on both servers.
func TestS16DeleteOnPeerKillsCommand(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	r.bootB()
	gate := fakeoai.NewGate()
	cmd := jsonArgs(map[string]any{"cmd": `echo $$ > fg.pid; exec sleep 600`, "shell": "/bin/sh", "yield_time_ms": 600000})
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command", Arguments: cmd}}})
	adm := r.a.newTree(r.preset, "go")
	st := r.a.follow(adm, "")
	reached(t, gate)
	gate.Release()
	testkit.Eventually(t, "the foreground command running", testkit.Patience, func() bool { return r.pc.alive("fg.pid") })

	r.b.call(http.MethodDelete, "/api/branches/"+adm.Branch, nil, http.StatusNoContent, nil)

	testkit.Eventually(t, "the command to die", testkit.Patience, func() bool { return !r.pc.alive("fg.pid") })
	testkit.Eventually(t, "its record freed", testkit.Patience, func() bool { return r.pc.records() == 0 })
	es := st.toEndBy(t, time.Now().Add(testkit.Patience))
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("the run ended with %s", end.Raw)
	}
	var run struct {
		Outcome struct {
			Kind string `json:"kind"`
		} `json:"outcome"`
	}
	r.b.call(http.MethodGet, "/api/runs/"+adm.Run, nil, http.StatusOK, &run)
	if run.Outcome.Kind != "stopped" {
		t.Fatalf("run outcome %q, want stopped", run.Outcome.Kind)
	}
	for _, p := range []*proc{r.a, r.b} {
		refusesAppend(t, r, p, adm.Branch)
	}
	if n := len(r.up.Requests()); n != 2 {
		t.Fatalf("upstream calls = %d, want 2: the delete must not start a run", n)
	}
}

// The same for commands a branch left running in the background, beside a
// second branch on the same computer: only the deleted branch's command
// dies and has its record freed, the other's task goes on.
func TestS16DeleteOnPeerKillsBackgroundCommand(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	r.bootB()
	doomed, _ := r.startOnA(nil, `echo $$ > doomed.pid; exec sleep 600`)
	kept, _ := r.startOnA(nil, `echo $$ > kept.pid; exec sleep 600`)

	r.b.call(http.MethodDelete, "/api/branches/"+doomed, nil, http.StatusNoContent, nil)

	testkit.Eventually(t, "the deleted branch's command to die", testkit.Patience, func() bool { return !r.pc.alive("doomed.pid") })
	testkit.Eventually(t, "its record freed", testkit.Patience, func() bool { return r.pc.records() == 1 })
	if !r.pc.alive("kept.pid") {
		t.Fatal("the delete stopped the other branch's command")
	}
	if got := r.a.tasks(kept)["call_a"].Status; got != "running" {
		t.Fatalf("the other branch's task is %q, want running", got)
	}
	for _, p := range []*proc{r.a, r.b} {
		refusesAppend(t, r, p, doomed)
	}
	if n := len(r.up.Requests()); n != 6 {
		t.Fatalf("upstream calls = %d, want 6: the delete must not start a run", n)
	}
}

// A command's record on the computer is freed once its end is committed,
// in the background and in the foreground alike (old: the process release
// after the durable terminal result). The background command's end wakes
// the branch, whose run runs a foreground command.
func TestCommandEndFreesItsRecord(t *testing.T) {
	t.Parallel()
	r := newMachineRig(t)
	fg := fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command",
		Arguments: jsonArgs(map[string]any{"cmd": "echo fg-done", "shell": "/bin/sh", "yield_time_ms": 30000})}}}
	branch, _ := r.startOnA([]fakeoai.Reply{fg, fakeoai.Text("noted")}, `while [ ! -e go ]; do sleep 0.05; done; echo bg-done`)
	if n := r.pc.records(); n != 1 {
		t.Fatalf("%d records for one running command", n)
	}
	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	testkit.Eventually(t, "the background task completed", testkit.Patience, func() bool {
		return r.a.tasks(branch)["call_a"].Status == "completed"
	})
	testkit.Eventually(t, "the foreground call's result", testkit.Patience, func() bool {
		return strings.Contains(r.resultOf("call_fg"), "fg-done")
	})
	testkit.Eventually(t, "both records freed", testkit.Patience, func() bool { return r.pc.records() == 0 })
}
