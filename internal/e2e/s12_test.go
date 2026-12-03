//go:build e2e

package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestS12DrainYieldsAndResumes(t *testing.T) {
	t.Parallel()
	s12(t, sqliteEngine)
}

// drainProbeDelay mirrors host/app.DrainProbeDelay: attempts are told to
// yield only after it, once the probes have reported not-ready.
const drainProbeDelay = 5 * time.Second

const todoArgs = `{"todos":[{"content":"Ship it","activeForm":"Shipping it","status":"in_progress"}]}`

// s12: SIGTERM lands while round 1's model call is in flight. The round
// completes and commits, its tool runs, the attempt yields at the next
// boundary, and the process exits drained. A restart over the same store
// takes the run from history: round 1 is not asked again, and round 2
// finishes the run. A reader resuming from before the drain sees the tool
// result once, whichever process recorded it.
func s12(t *testing.T, eng engine) *transcript {
	gate := fakeoai.NewGate()
	up := fakeoai.New(t,
		fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "call_1", Name: "TodoWrite", Arguments: todoArgs}},
			Hold: gate, HoldBefore: 0},
		fakeoai.Text("done"))
	dir := t.TempDir()
	dsn, state := eng.dsn(t), filepath.Join(dir, "state")
	a := startServer(t, "first", dsn, state)
	preset := a.configure(up, "todo")
	adm := a.newTree(preset, "plan it")

	first := a.follow(adm, "")
	// The first event with a cursor: the attempt has started; its model
	// call is held.
	before := first.until(t, func(e event) bool { return e.ID != "" })
	<-gate.Reached()
	first.close()

	a.signal(syscall.SIGTERM)
	eventually(t, "first not ready", func() bool {
		code, _ := a.do(http.MethodGet, "/readyz", nil)
		return code == http.StatusServiceUnavailable
	})
	time.Sleep(drainProbeDelay + time.Second)
	gate.Release()
	a.terminate()
	if !strings.Contains(a.logs(), "stopped: drained") {
		t.Fatalf("first did not drain within grace:\n%s", a.logs())
	}

	b := startServer(t, "second", dsn, state)
	after := b.resume(adm, before[len(before)-1].ID).toEnd(t)
	if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("resumed run ended with %s", end.Raw)
	}
	if got := text(after); got != "done" {
		t.Fatalf("resumed text = %q, want %q", got, "done")
	}
	if n := strings.Count(types(visible(after)), "TOOL_CALL_RESULT"); n != 1 {
		t.Fatalf("resumed stream shows %d tool results, want 1: %s", n, types(after))
	}
	reqs := up.Requests()
	if len(reqs) != 2 {
		t.Fatalf("upstream calls = %d, want 2: round 1 must not be asked again", len(reqs))
	}
	if !strings.Contains(string(reqs[1].Body), `"tool_call_id":"call_1"`) {
		t.Fatalf("round 2 request lacks the tool result: %s", reqs[1].Body)
	}

	sameCallIDs(t, before, after)
	tr := newTranscript()
	tr.events("before", before)
	tr.events("after", after)
	h := b.history(adm.Branch)
	tr.history("history", h)
	if got := roles(h); got != "user assistant tool assistant" {
		t.Fatalf("history roles = %q", got)
	}
	return tr
}

func roles(es []entry) string {
	var rs []string
	for _, e := range es {
		rs = append(rs, e.Body.Role)
	}
	return strings.Join(rs, " ")
}
