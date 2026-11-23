//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// exitCode waits for p to exit within d and returns its code.
func exitCode(t *testing.T, p *proc, d time.Duration) int {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(d):
		t.Fatalf("%s did not exit within %v\n%s", p.name, d, p.logs())
	}
	if p.err == nil {
		return 0
	}
	if ee, ok := p.err.(*exec.ExitError); ok {
		return ee.ExitCode()
	}
	t.Fatalf("%s: wait: %v", p.name, p.err)
	return -1
}

// TestShutdownPastBudgetExitsAtBudget (code:platform#34, docs-3#44): the
// model call never returns, grace is 2s. SIGTERM makes the process exit
// within grace+1s with code 1 and leave the run running. A second process
// on the same store takes the run over once the lease lapses, and the final
// reply appears once. (That the takeover counts a retry is asserted in
// work/app: e2e reads no store.)
func TestShutdownPastBudgetExitsAtBudget(t *testing.T) {
	stuck := fakeoai.NewGate()
	t.Cleanup(stuck.Release)
	up := fakeoai.New(t,
		fakeoai.Reply{Content: []string{"never"}, Hold: stuck, HoldBefore: 0},
		fakeoai.Text("final reply"))
	dir := t.TempDir()
	dsn, state := sqliteEngine.dsn(t), filepath.Join(dir, "state")
	const grace = 2 * time.Second
	flags := []string{"--lease-ttl=3s", "--drain-grace=2s", "--drain-probe-delay=0s"}
	a := startServer(t, "first", dsn, state, flags...)
	preset := a.configure(up, "todo")
	adm := a.newTree(preset, "hello")
	<-stuck.Reached()

	start := time.Now()
	a.signal(syscall.SIGTERM)
	if code := exitCode(t, a, grace+time.Second); code != 1 {
		t.Fatalf("exit code %d after %v, want 1 past the budget\n%s", code, time.Since(start), a.logs())
	}
	if !strings.Contains(a.logs(), "stopped: deadline") {
		t.Fatalf("first did not stop at the deadline:\n%s", a.logs())
	}

	b := startServer(t, "second", dsn, state, flags...)
	after := b.follow(adm.Exec, "").toEnd(t)
	if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("taken-over run ended with %s", end.Raw)
	}
	h := b.history(adm.Branch)
	if got := roles(h); got != "user assistant" {
		t.Fatalf("history roles = %q, want one reply and no partial", got)
	}
	if got := strings.Count(text(visible(after)), "final reply"); got != 1 {
		t.Fatalf("final reply shown %d times", got)
	}
}

// TestDrainSendQueuesForTheNextProcess (发版期间用户消息持久排队): a message
// posted while the process drains is admitted (202, never 5xx) as durable
// work, and the next process answers it once.
func TestDrainSendQueuesForTheNextProcess(t *testing.T) {
	gate := fakeoai.NewGate()
	up := fakeoai.New(t,
		fakeoai.Reply{Content: []string{"first"}, Hold: gate, HoldBefore: 0},
		fakeoai.Text("answer"))
	dir := t.TempDir()
	dsn, state := sqliteEngine.dsn(t), filepath.Join(dir, "state")
	a := startServer(t, "first", dsn, state)
	preset := a.configure(up, "todo")
	a.newTree(preset, "keep busy")
	<-gate.Reached()

	a.signal(syscall.SIGTERM)
	eventually(t, "first not ready", func() bool {
		code, _ := a.do(http.MethodGet, "/readyz", nil)
		return code == http.StatusServiceUnavailable
	})
	code, body := a.do(http.MethodPost, "/api/trees", message(preset, "late message"))
	if code != http.StatusAccepted {
		t.Fatalf("POST during the drain = %d %s, want 202", code, body)
	}
	if strings.Contains(string(body), "internal_error") {
		t.Fatalf("POST during the drain answered %s", body)
	}
	time.Sleep(drainProbeDelay + time.Second)
	gate.Release()
	a.terminate()

	var late admission
	if err := json.Unmarshal(body, &late); err != nil || late.Exec == "" {
		t.Fatalf("admission %s: %v", body, err)
	}
	b := startServer(t, "second", dsn, state)
	after := b.follow(late.Exec, "").toEnd(t)
	if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("late run ended with %s", end.Raw)
	}
	n := 0
	for _, r := range up.Requests() {
		if strings.Contains(string(r.Body), "late message") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("upstream saw the late message %d times, want once", n)
	}
}
