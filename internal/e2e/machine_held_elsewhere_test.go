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

// The run's attempt is on A while the user's computer is connected to B:
// A's calls reach the computer through B. A foreground command is running
// there when the run is stopped on B. The command dies, the run ends
// stopped on both servers' followers, the command was started once, and the
// branch takes the next message.
func TestComputerHeldOnBStoppedOnB(t *testing.T) {
	r := newMachineRig(t)
	r.bootB()
	r.pc.proxy.online(r.b.addr())
	r.pc.proxy.cut()
	testkit.Eventually(t, "B holding the computer", bootTimeout, func() bool { return r.b.holds(r.pc.id) })

	gate := fakeoai.NewGate()
	cmd := jsonArgs(map[string]any{"cmd": `echo x >> starts; echo $$ > fg.pid; exec sleep 600`, "shell": "/bin/sh", "yield_time_ms": 600000})
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command", Arguments: cmd}}})
	body := message(r.preset, "go")
	var adm admission
	r.a.call(http.MethodPost, "/trees", body, http.StatusAccepted, &adm)
	sa, sb := r.a.follow(adm.Exec, ""), r.b.follow(adm.Exec, "")
	reached(t, gate)
	gate.Release()
	r.a.approveMount(t, adm.Run)
	testkit.Eventually(t, "the foreground command running", testkit.Patience, func() bool { return r.pc.alive("fg.pid") })

	r.b.call(http.MethodPost, "/v1/runs/stop", map[string]any{"key": body["key"]}, http.StatusNoContent, nil)

	testkit.Eventually(t, "the command to die", testkit.Patience, func() bool { return !r.pc.alive("fg.pid") })
	deadline := time.Now().Add(testkit.Patience)
	for _, st := range []*stream{sa, sb} {
		es := st.toEndBy(t, deadline)
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" {
			t.Fatalf("a follower's stream ended with %s", end.Raw)
		}
	}
	var run struct {
		Outcome struct {
			Kind string `json:"kind"`
		} `json:"outcome"`
	}
	r.a.call(http.MethodGet, "/runs/"+adm.Run, nil, http.StatusOK, &run)
	if run.Outcome.Kind != "stopped" {
		t.Fatalf("run outcome %q, want stopped", run.Outcome.Kind)
	}
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times", strings.Count(string(starts), "x"))
	}
	if n := chatCalls(r.up); n != 2 {
		t.Fatalf("upstream calls = %d, want 2: the stop must not start a run", n)
	}
	r.up.Enqueue(fakeoai.Text("after the stop"))
	// The stopped attempt may still hold the branch's writer key, which
	// queues the message for a wake run: the reply then has no execution.
	r.b.send(adm.Branch, r.preset, "again")
	testkit.Eventually(t, "the next message answered", testkit.Patience, func() bool {
		es := r.b.history(adm.Branch)
		return len(es) > 0 && es[len(es)-1].text() == "after the stop"
	})
}
