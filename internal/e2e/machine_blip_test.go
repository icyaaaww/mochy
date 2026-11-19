//go:build e2e

package e2e

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// configureMachineOnly binds one catalog model to a channel the user's
// computer sends from, and returns the preset and the channel's client key.
func configureMachineOnly(c *client, up *fakeoai.Server, machine string) (string, string) {
	c.t.Helper()
	var m struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	c.call(http.MethodPost, "/catalog", map[string]any{
		"name": "Fake", "capabilities": map[string]any{
			"in": []string{"text"}, "out": []string{"text"}, "context_window": 128000, "max_output": 8192,
		},
	}, http.StatusCreated, &m)
	var ch struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, "/channels", map[string]any{
		"name": "home", "base_url": up.URL(), "format": "openai",
		"location": map[string]any{"kind": "machine", "machine_id": machine}, "key": map[string]any{"plain": "sk-home"},
	}, http.StatusCreated, &ch)
	c.call(http.MethodPost, "/catalog/"+m.ID+"/bind", map[string]any{
		"version": m.Version, "channel": ch.ID, "upstream": upstreamModel,
	}, http.StatusOK, nil)
	var p struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, "/agents", map[string]any{"id": "e2e",
		"spec": map[string]any{"name": "e2e", "instructions": "You are a test agent.", "model": m.ID,
			"mode": "agent", "tool_groups": []string{"shell"}, "skills": []string{}},
	}, http.StatusCreated, &p)
	return p.ID, ch.ID
}

// upstreamResult is call's result in the last upstream request that holds
// one: what the model was told after the tool ran.
func upstreamResult(t *testing.T, up *fakeoai.Server, call string) string {
	t.Helper()
	reqs := up.Requests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if res, ok := toolResults(t, reqs[i].Body)[call]; ok {
			return res
		}
	}
	return ""
}

// A model request streaming over the computer's relay and a foreground
// exec_command on that computer are both in flight when the computer's
// connection drops and comes back well within its grace. The relayed reply
// arrives whole and once, the command's output and result arrive once, and
// the command was started once: a short reconnect loses nothing.
func TestRelayAndExecShareABlip(t *testing.T) {
	if !supported() {
		t.Skip("the mochy client runs commands on darwin and linux only")
	}
	up := fakeoai.New(t)
	s := startServer(t, "server", pgEngine.dsn(t), filepath.Join(t.TempDir(), "state"), machinesConfig(t, 120)...)
	pc := pairComputer(t, s)
	pc.start()
	eventually(t, "the computer online", func() bool { return s.online(pc.id) })
	preset, _ := configureMachineOnly(s.client, up, pc.id)

	gate := fakeoai.NewGate()
	t.Cleanup(gate.Release)
	up.Enqueue(fakeoai.Reply{Content: []string{"part-1", "part-2", "part-3"}, Hold: gate, HoldBefore: 1})
	streamedLabel := key()
	streamed := s.newTree(preset, streamedLabel)
	st := s.follow(streamed.Exec, "")
	reached(t, gate)

	const fg = `echo x >> starts; echo $$ > fg.pid; echo begin
while [ ! -e go ]; do sleep 0.05; done; echo end-$((40+2))`
	up.Enqueue(fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_fg", Name: "exec_command",
		Arguments: jsonArgs(map[string]any{"cmd": fg, "shell": "/bin/sh", "yield_time_ms": 600000})}}}, fakeoai.Text("ran it"))
	exec := s.newTree(preset, "run it")
	et := s.follow(exec.Exec, "")
	s.approveMount(t, exec.Run)
	testkit.Eventually(t, "the foreground command running", testkit.Patience, func() bool { return pc.alive("fg.pid") })

	// Every connection drops and new ones are let through at once: the
	// client reconnects inside the machine's pending grace.
	pc.proxy.cut()
	gate.Release()

	se := st.toEndBy(t, time.Now().Add(bootTimeout))
	if end := se[len(se)-1]; end.Type != "RUN_FINISHED" || text(se) != "part-1part-2part-3" {
		t.Fatalf("the relayed reply ended with %s, text %q", end.Raw, text(se))
	}
	if err := os.WriteFile(pc.path("go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ee := et.toEndBy(t, time.Now().Add(bootTimeout))
	if end := ee[len(ee)-1]; end.Type != "RUN_FINISHED" || text(ee) != "ran it" {
		t.Fatalf("the command's run ended with %s, text %q", end.Raw, text(ee))
	}
	res := upstreamResult(t, up, "call_fg")
	for _, want := range []string{"begin", "end-42", "Process exited with code 0"} {
		if n := strings.Count(res, want); n != 1 {
			t.Fatalf("%q in the call's result %d times, want once: %q", want, n, res)
		}
	}
	if starts, _ := os.ReadFile(pc.path("starts")); string(starts) != "x\n" {
		t.Fatalf("the command started %d times, want once", strings.Count(string(starts), "x"))
	}
	// The streamed request reached the upstream once: chunks are not
	// re-sent by the relay, only resumed from where the connection left
	// them. The command's run asked twice (its tool round and its answer).
	if n := chatRequestsWith(up, streamedLabel); n != 1 {
		t.Fatalf("the streamed request reached the upstream %d times, want once", n)
	}
	if n := chatRequestsWith(up, "run it"); n != 2 {
		t.Fatalf("the command's request reached the upstream %d times, want twice", n)
	}
}

// chatRequestsWith counts the upstream's chat requests whose body holds s.
func chatRequestsWith(up *fakeoai.Server, s string) int {
	n := 0
	for _, r := range up.ChatRequests() {
		if strings.Contains(string(r.Body), s) {
			n++
		}
	}
	return n
}
