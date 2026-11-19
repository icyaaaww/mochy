//go:build e2e

package e2e

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// held is a reply that streams one piece the client can see and then
// holds until gate is released; the server's stream trails the upstream
// by a delta, hence the extra piece before the hold.
func held(gate *fakeoai.Gate, pieces ...string) fakeoai.Reply {
	return fakeoai.Reply{Content: pieces, Hold: gate, HoldBefore: 2}
}

// S4 part 1: A is SIGKILLed mid-attempt. B, over the same PostgreSQL,
// takes the writer lease once it expires, with the gen one higher, and
// the client that resumes on B gets round_reset and then the full reply.
func TestS4KillTakeover(t *testing.T) {
	dsn := pgEngine.dsn(t)
	gate := fakeoai.NewGate()
	up := fakeoai.New(t, held(gate, "par", "tial", "ly"), fakeoai.Text("full answer"))
	dir := t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"), leaseFlags...)
	preset := a.configure(up)
	adm := a.newTree(preset, "hi")
	seen := a.follow(adm.Exec, "").until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })
	<-gate.Reached()
	a.kill()

	b := startServer(t, "B", dsn, filepath.Join(dir, "b"), leaseFlags...)
	last := seen[len(seen)-1].ID
	after := b.follow(adm.Exec, last).toEnd(t)
	reset := -1
	for i, e := range after {
		if _, ok := e.roundReset(); ok {
			reset = i
			break
		}
	}
	if reset < 0 {
		t.Fatalf("resumed stream has no round_reset: %s", types(after))
	}
	if g, want := gen(t, after[reset].ID), gen(t, last)+1; g != want {
		t.Fatalf("B's gen = %d, want %d", g, want)
	}
	if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("stream ended with %s", end.Raw)
	}
	if got := text(after); got != "full answer" {
		t.Fatalf("text after round_reset = %q", got)
	}
	if got := texts(b.history(adm.Branch)); got != "hi|full answer" {
		t.Fatalf("history = %q", got)
	}
}

// S4 part 2: A is SIGSTOPped mid-attempt until its lease expires and B
// finishes the run. After SIGCONT, A's model call completes, but its
// append is refused: history keeps B's reply only.
func TestS4StoppedHolderFenced(t *testing.T) {
	dsn := pgEngine.dsn(t)
	gate := fakeoai.NewGate()
	up := fakeoai.New(t, held(gate, "sta", "le ", "reply"), fakeoai.Text("fresh reply"))
	dir := t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"), leaseFlags...)
	preset := a.configure(up)
	adm := a.newTree(preset, "hi")
	a.follow(adm.Exec, "").until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })
	<-gate.Reached()
	a.signal(syscall.SIGSTOP)

	b := startServer(t, "B", dsn, filepath.Join(dir, "b"), leaseFlags...)
	after := b.follow(adm.Exec, "").toEnd(t)
	if got := text(after); got != "fresh reply" {
		t.Fatalf("B's text = %q", got)
	}

	a.signal(syscall.SIGCONT)
	gate.Release()
	// A learns on its next renewal that its liveness row expired and
	// stops itself; its reply and append, if they still run, run into the
	// fence. Once A has exited nothing of A's is in flight, so the history
	// B read is the final one.
	eventually(t, "A to find its liveness row gone", func() bool {
		return strings.Contains(a.logs(), "store: process stopped")
	})
	if code, _ := a.do(http.MethodGet, "/livez", nil); code != http.StatusOK {
		t.Fatalf("A after the refused append: /livez = %d", code)
	}
	a.terminate()
	if got := texts(b.history(adm.Branch)); got != "hi|fresh reply" {
		t.Fatalf("history = %q: A's stale append landed", got)
	}
	if n := len(up.Requests()); n != 2 {
		t.Fatalf("upstream calls = %d, want 2", n)
	}
}

// gen is the gen of an event id "gen.offset".
func gen(t *testing.T, id string) int {
	t.Helper()
	var g, off int
	if _, err := fmt.Sscanf(id, "%d.%d", &g, &off); err != nil {
		t.Fatalf("event id %q: %v", id, err)
	}
	return g
}
