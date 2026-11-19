//go:build e2e

package e2e

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The holder is killed while a foreground command it started on the user's
// computer is still running. The computer reconnects to the next holder,
// which takes the run over from its history: the call has no result yet,
// so it is asked again, and the command is not started a second time. Its
// output reaches the model once, as the result of that one call, and the
// run ends. Authority: the order of a tool's side effect and its result
// (execution design), the dedup key of a started command.
func TestKillAtToolBoundary(t *testing.T) {
	const ttl = 5 * time.Second
	r := newMachineRig(t, "--lease-ttl", ttl.String())
	r.bootB()
	const fg = `echo x >> starts; echo $$ > fg.pid; echo out-$((40+1))
while [ ! -e go ]; do sleep 0.05; done; echo out-$((40+2))`
	gate := fakeoai.NewGate()
	r.up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_use", Name: "use_environment", Arguments: useOnce(r.pc.id)}}, Hold: gate},
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command",
			Arguments: jsonArgs(map[string]any{"cmd": fg, "shell": "/bin/sh", "yield_time_ms": 600000})}}},
		fakeoai.Text("done"))
	adm := r.a.newTree(r.preset, "go")
	reached(t, gate)
	gate.Release()
	r.a.approveMount(t, adm.Run)
	testkit.Eventually(t, "the foreground command running", testkit.Patience, func() bool { return r.pc.alive("fg.pid") })

	// The computer goes to B when its connection to A ends with A.
	r.pc.proxy.online(r.b.addr())
	r.a.kill()
	testkit.Eventually(t, "the computer online on B", bootTimeout, func() bool { return r.b.online(r.pc.id) })
	st := r.b.follow(adm.Exec, "")
	st.until(t, func(e event) bool { _, ok := e.roundReset(); return ok })
	if err := os.WriteFile(r.pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	es := st.toEndBy(t, time.Now().Add(bootTimeout))
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "done" {
		t.Fatalf("the run ended with %s, text %q", end.Raw, text(es))
	}
	if starts, _ := os.ReadFile(r.pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times, want once", strings.Count(string(starts), "x"))
	}
	if n := chatCalls(r.up); n != 3 {
		t.Fatalf("upstream calls = %d, want 3: the call is asked again, the model is not", n)
	}
	res := r.resultOf("call_fg")
	for _, s := range []string{"Process exited with code 0", "out-41", "out-42"} {
		if n := strings.Count(res, s); n != 1 {
			t.Fatalf("%q in the call's result %d times, want once: %q", s, n, res)
		}
	}
	oneResultPerCall(t, r.b, "the takeover", "main", adm.Branch)
}
