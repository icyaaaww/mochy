//go:build e2e

package e2e

import (
	"errors"
	"net/http"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// stopRounds is how many stops each side gets.
const stopRounds = 10

// stopOnce admits a held run on holder while peer is frozen, so holder
// claims it, then follows the run on both and stops it through via. Both
// followers must see the run end stopped.
func stopOnce(t *testing.T, up *fakeoai.Server, preset string, holder, peer, via *proc) {
	t.Helper()
	gate := fakeoai.NewGate()
	up.Enqueue(held(gate, "par", "tial", "ly"))
	peer.signal(syscall.SIGSTOP)
	body := message(preset, "stop me")
	var adm admission
	holder.call(http.MethodPost, "/api/trees", body, http.StatusAccepted, &adm)
	reached(t, gate)
	peer.signal(syscall.SIGCONT)
	content := func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" }
	streams := []*stream{holder.follow(adm, ""), peer.follow(adm, "")}
	seen := make([][]event, len(streams))
	for i, s := range streams {
		seen[i] = s.until(t, content)
	}
	via.call(http.MethodPost, "/api/runs/stop", map[string]any{"key": body["key"]}, http.StatusNoContent, nil)
	deadline := time.Now().Add(testkit.Patience)
	for i, st := range streams {
		es := append(seen[i], st.toEndBy(t, deadline)...)
		end := es[len(es)-1]
		if end.Type != "RUN_FINISHED" || end.Outcome == nil || end.Outcome.Type != "cancelled" ||
			end.RunID != body["key"] || text(es) != "par" {
			t.Fatalf("stream %d ended with %s, text %q, want cancelled %s with par", i, end.Raw, text(es), body["key"])
		}
	}
	var run struct {
		Outcome struct {
			Kind string `json:"kind"`
		} `json:"outcome"`
	}
	holder.call(http.MethodGet, "/api/runs/"+adm.Run, nil, http.StatusOK, &run)
	if run.Outcome.Kind != "stopped" {
		t.Fatalf("run outcome %q, want stopped", run.Outcome.Kind)
	}
	h := peer.history(adm.Branch)
	if len(h) != 2 || roles(h) != "user assistant" || texts(h) != "stop me|par" {
		t.Fatalf("peer history after stopping %s: roles %q, text %q", adm.Run, roles(h), texts(h))
	}
	if reply := h[1]; reply.Body.Origin.Run != adm.Run || !reply.Body.Incomplete || reply.Body.Superseded {
		t.Fatalf("peer history after stopping %s: want the partial reply, got %s", adm.Run, reply.Raw)
	}
}

// TestStopOnHolderAndOnPeer (D-r4-2, D-r4-16): a stop request on the
// instance holding the run and one on another instance take the same
// path. Both followers see RUN_FINISHED (stopped) either way.
func TestStopOnHolderAndOnPeer(t *testing.T) {
	t.Parallel()
	dsn := pgEngine.dsn(t)
	dir := t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"))
	b := startServer(t, "B", dsn, filepath.Join(dir, "b"))
	stopBothWays(t, a, b)
}

// TestStopOnHolderAndOnPeerRedisBus: the same with the two servers' Hints
// over Redis instead of NOTIFY. After Redis restarts empty, dropping both
// servers' connections and whatever was sent meanwhile, a stop on the peer
// still ends the run on both followers.
func TestStopOnHolderAndOnPeerRedisBus(t *testing.T) {
	t.Parallel()
	dsn := pgEngine.dsn(t)
	m := miniredis.RunT(t)
	bus := []string{"--hint-bus-url", "redis://" + m.Addr() + "/0"}
	dir := t.TempDir()
	a := startServer(t, "A", dsn, filepath.Join(dir, "a"), bus...)
	b := startServer(t, "B", dsn, filepath.Join(dir, "b"), bus...)
	if chs := m.PubSubChannels("mochy:hints:*"); len(chs) != 1 || m.PubSubNumSub(chs[0])[chs[0]] != 2 {
		t.Fatalf("channels %v: want both servers on one instance channel", chs)
	}
	up, preset := stopBothWays(t, a, b)
	m.Close()
	// An ephemeral listener can briefly take the port between Close and
	// Restart. Both clients must still reconnect to the original address.
	testkit.EventuallyNoError(t, "Redis to rebind its port", testkit.Patience, func() error {
		err := m.Restart()
		if err != nil && !errors.Is(err, syscall.EADDRINUSE) {
			t.Fatal(err)
		}
		return err
	})
	stopOnce(t, up, preset, a, b, b)
}

// stopBothWays runs stopRounds stops through each of holder and peer; it
// returns the upstream and preset for more rounds.
func stopBothWays(t *testing.T, a, b *proc) (*fakeoai.Server, string) {
	t.Helper()
	up := fakeoai.New(t)
	preset := a.configure(up)
	for i := range 2 * stopRounds {
		via := a
		if i%2 == 1 {
			via = b
		}
		stopOnce(t, up, preset, a, b, via)
	}
	return up, preset
}
