//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

// A crash can also exit nonzero and leave work for a peer to take over.
func requireDeadlineExit(t *testing.T, p *proc, timeout time.Duration) {
	t.Helper()
	if code := exitCode(t, p, timeout); code != 1 || !strings.Contains(p.logs(), "stopped: deadline") {
		t.Fatalf("%s exited %d after SIGTERM, want 1 at the drain deadline\n%s", p.name, code, p.logs())
	}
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
	reached(t, stuck)

	a.signal(syscall.SIGTERM)
	requireDeadlineExit(t, a, grace+time.Second)

	b := startServer(t, "second", dsn, state, flags...)
	after := b.follow(adm, "").toEnd(t)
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

// Observe the held run independently of any reader that will resume on
// the next process. During the probe window new messages are still accepted.
func beginDrain(t *testing.T, a *proc, busy admission) *stream {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), bootTimeout)
	t.Cleanup(cancel)
	probe, err := a.dial(ctx, busy, "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.signal(syscall.SIGTERM)
	eventually(t, "first draining", func() bool {
		code, body := a.do(http.MethodGet, "/readyz", nil)
		var status struct{ State string }
		if err := json.Unmarshal(body, &status); err != nil {
			t.Fatalf("readyz: %v", err)
		}
		return code == http.StatusServiceUnavailable && status.State == "draining"
	})
	return probe
}

// The listener stays open until the held call returns. At the end of the
// probe window the server cuts active streams and drops new API requests.
func waitForAPIDrain(t *testing.T, a *proc, probe *stream) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	select {
	case err := <-probe.errc:
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("held stream ended with %v, want an interrupted response", err)
		}
	case <-ctx.Done():
		t.Fatal("held stream still open after the probe window")
	}
	resp, err := a.http.Do(a.request(http.MethodGet, "/api/health", nil).WithContext(ctx))
	if err == nil {
		resp.Body.Close()
		t.Fatalf("API still answered %d after the stream was cut", resp.StatusCode)
	}
	if !errors.Is(err, io.EOF) {
		t.Fatalf("API after drain: %v, want connection dropped before the response", err)
	}
}

// TestDrainSendQueuesForTheNextProcess: one send completes during the
// probe window, another only reaches admission once A has stopped claiming.
// Both get 202 and one answer each; only B can answer the second.
func TestDrainSendQueuesForTheNextProcess(t *testing.T) {
	gate := fakeoai.NewGate()
	up := fakeoai.New(t,
		fakeoai.Reply{Content: []string{"first"}, Hold: gate, HoldBefore: 0},
		fakeoai.Text("answer"), fakeoai.Text("answer"))
	dir := t.TempDir()
	dsn, state := sqliteEngine.dsn(t), filepath.Join(dir, "state")
	a := startServer(t, "first", dsn, state)
	preset := a.configure(up, "todo")
	busy := a.newTree(preset, "keep busy")
	reached(t, gate)

	probe := beginDrain(t, a, busy)
	code, body := a.do(http.MethodPost, "/api/trees", message(preset, "late message"))
	if code != http.StatusAccepted {
		t.Fatalf("POST during the drain = %d %s, want 202", code, body)
	}
	if strings.Contains(string(body), "internal_error") {
		t.Fatalf("POST during the drain answered %s", body)
	}
	var late admission
	if err := json.Unmarshal(body, &late); err != nil || late.Exec == "" {
		t.Fatalf("admission %s: %v", body, err)
	}

	const pending = "request across shutdown"
	queued := postAcrossDrain(t, a, probe, gate, message(preset, pending))
	if code := exitCode(t, a, bootTimeout); code != 0 || !strings.Contains(a.logs(), "stopped: drained") {
		t.Fatalf("first server exited with %d, want drained:\n%s", code, a.logs())
	}
	if n := chatRequestsWith(up, pending); n != 0 {
		t.Fatalf("first server ran the pending message %d times", n)
	}
	b := startServer(t, "second", dsn, state)
	for _, send := range []struct {
		msg string
		adm admission
	}{{"late message", late}, {pending, queued}} {
		after := b.follow(send.adm, "").toEnd(t)
		if end := after[len(after)-1]; end.Type != "RUN_FINISHED" {
			t.Fatalf("%q ended with %s", send.msg, end.Raw)
		}
		if got := text(after); got != "answer" {
			t.Fatalf("reply to %q on the second server = %q, want answer", send.msg, got)
		}
		if got := texts(b.history(send.adm.Branch)); got != send.msg+"|answer" {
			t.Fatalf("history for %q = %q", send.msg, got)
		}
		if n := chatRequestsWith(up, send.msg); n != 1 {
			t.Fatalf("upstream saw %q %d times, want once", send.msg, n)
		}
	}
	if n := len(up.Requests()); n != 3 {
		t.Fatalf("upstream saw %d requests, want the held run and both sends", n)
	}
}

// A 100 response means the handler is reading the body. Shutdown closes
// the listener after work drains but waits for this in-flight handler.
// Finish the POST then, before A retires its store.
func postAcrossDrain(t *testing.T, a *proc, probe *stream, gate *fakeoai.Gate, msg map[string]any) admission {
	t.Helper()
	body, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimPrefix(a.base, "http://")
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	const header = "POST /api/trees HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n" +
		"Content-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: %d\r\n\r\n"
	if _, err := fmt.Fprintf(conn, header, addr, a.token, len(body)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	read := func(want int) *http.Response {
		t.Helper()
		resp, err := http.ReadResponse(reader, nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != want {
			t.Fatalf("in-flight POST = %s, want %d", resp.Status, want)
		}
		return resp
	}
	read(http.StatusContinue).Body.Close()
	waitForAPIDrain(t, a, probe)
	gate.Release()
	a.signal(syscall.SIGTERM)
	eventually(t, "first listener closed", func() bool {
		c, err := net.DialTimeout("tcp", addr, time.Second)
		if errors.Is(err, syscall.ECONNREFUSED) {
			return true
		}
		if err != nil {
			t.Fatal(err)
		}
		c.Close()
		return false
	})
	if _, err := conn.Write(body); err != nil {
		t.Fatal(err)
	}
	resp := read(http.StatusAccepted)
	defer resp.Body.Close()
	var adm admission
	if err := json.NewDecoder(resp.Body).Decode(&adm); err != nil || adm.Exec == "" {
		t.Fatalf("in-flight admission %+v: %v", adm, err)
	}
	return adm
}
