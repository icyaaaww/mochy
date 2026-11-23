//go:build e2e

package e2e

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/pg"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// configureMachineThenServer binds one catalog model to the channel that
// sends from machine first, then to the channel the server sends from.
func configureMachineThenServer(c *client, upMachine *fakeoai.Server, machine string, upServer *fakeoai.Server) (preset, first, second string) {
	c.t.Helper()
	var m struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	c.call(http.MethodPost, "/api/catalog", map[string]any{
		"name": "Fake", "capabilities": map[string]any{
			"in": []string{"text"}, "out": []string{"text"}, "context_window": 128000, "max_output": 8192,
		},
	}, http.StatusCreated, &m)
	for i, ch := range []struct {
		name     string
		up       *fakeoai.Server
		location map[string]any
	}{
		{"home", upMachine, map[string]any{"kind": "machine", "machine_id": machine}},
		{"server", upServer, map[string]any{"kind": "server"}},
	} {
		var created struct {
			ID string `json:"id"`
		}
		c.call(http.MethodPost, "/api/channels", map[string]any{
			"name": ch.name, "base_url": ch.up.URL(), "format": "openai",
			"location": ch.location, "key": map[string]any{"plain": "sk-" + ch.name},
		}, http.StatusCreated, &created)
		c.call(http.MethodPost, "/api/catalog/"+m.ID+"/bind", map[string]any{
			"version": m.Version, "channel": created.ID, "upstream": upstreamModel,
		}, http.StatusOK, &m)
		if i == 0 {
			first = created.ID
		} else {
			second = created.ID
		}
	}
	var p struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, "/api/agents", map[string]any{"id": "e2e",
		"spec": map[string]any{"name": "e2e", "instructions": "You are a test agent.", "model": m.ID,
			"mode": "chat", "tool_groups": []string{}, "skills": []string{}},
	}, http.StatusCreated, &p)
	return p.ID, first, second
}

// The branch's first channel sends from the user's computer and the second
// from the server. The computer drops in the middle of a streamed model
// call: that path is given up, its channel is not blamed, and the next
// channel serves the run. Once the computer is back, a new run within the
// default cache stickiness window stays on the server channel, and with
// stickiness disabled it starts on the first channel again. The first
// channel was already suspect, so the call spends its short budget and
// gives the path up without the full retry curve.
func TestMachineChannelOfflineMidRunThenBack(t *testing.T) {
	if !supported() {
		t.Skip("the mochy client runs commands on darwin and linux only")
	}
	upHome, upServer := fakeoai.New(t), fakeoai.New(t)
	dsn := pgEngine.dsn(t)
	s := startServer(t, "server", dsn, filepath.Join(t.TempDir(), "state"), machinesConfig(t, 1)...)
	pc := pairComputer(t, s)
	pc.start()
	eventually(t, "the computer online", func() bool { return s.online(pc.id) })
	preset, homeKey, _ := configureMachineThenServer(s.client, upHome, pc.id, upServer)

	// Make the machine channel suspect the fast way: its stored key stops
	// opening, one run gives it up for the server's channel, and the key is
	// put back.
	db, err := pg.Open(t.Context(), dsn, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var original []byte
	if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
		return query.Of(tx).QueryRow(`SELECT key_payload FROM model_channels WHERE id = ?`, homeKey).Scan(&original)
	}); err != nil {
		t.Fatal(err)
	}
	setKey := func(payload []byte) {
		t.Helper()
		if err := db.InTx(context.Background(), func(_ context.Context, tx store.Tx) error {
			_, err := query.Of(tx).Exec(`UPDATE model_channels SET key_payload = ? WHERE id = ?`, payload, homeKey)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	setKey([]byte("broken"))
	upServer.Enqueue(fakeoai.Text("marked"))
	mark := s.newTree(preset, "mark")
	if es := s.follow(mark.Exec, "").toEnd(t); text(es) != "marked" {
		t.Fatalf("the run that marks the channel = %q", text(es))
	}
	setKey(original)
	t.Cleanup(func() { setKey(original) })
	// The mark run blamed the machine channel; a failed path must not
	// touch that record.
	failureAt := func() int64 {
		t.Helper()
		var at int64
		if err := db.InTx(t.Context(), func(_ context.Context, tx store.Tx) error {
			return query.Of(tx).QueryRow(`SELECT COALESCE(MAX(failed_at), 0) FROM model_channel_failures`).Scan(&at)
		}); err != nil {
			t.Fatal(err)
		}
		return at
	}
	blamed := failureAt()
	if blamed == 0 {
		t.Fatal("the mark run did not blame the machine channel")
	}

	// Turn off stickiness for the mid-run disconnect probe so this run starts
	// on the machine channel despite the earlier fallback to the server.
	s.call(http.MethodPut, "/api/routing-policy", map[string]any{"sticky_ttl_sec": 0}, http.StatusOK, nil)
	gate := fakeoai.NewGate()
	t.Cleanup(gate.Release)
	upHome.Enqueue(fakeoai.Reply{Content: []string{"never sent"}, Hold: gate, HoldBefore: 0})
	upServer.Enqueue(fakeoai.Text("server reply"))
	adm := s.send(mark.Branch, preset, "go")
	reached(t, gate)

	// The computer leaves for good within this run: the call's retries
	// find no path and it moves to the server's channel by itself.
	pc.proxy.offline()
	es := s.follow(adm.Exec, "").toEndBy(t, time.Now().Add(2*time.Minute))
	if end := es[len(es)-1]; end.Type != "RUN_FINISHED" || text(es) != "server reply" {
		t.Fatalf("the run ended with %s, text %q", end.Raw, text(es))
	}
	if n := len(upHome.ChatRequests()); n != 1 {
		t.Fatalf("the machine channel was called %d times, want once", n)
	}
	if n := len(upServer.ChatRequests()); n != 2 {
		t.Fatalf("the server channel was called %d times, want twice", n)
	}
	if got := failureAt(); got != blamed {
		t.Fatalf("the failed path blamed the machine channel at %d; the mark run's record was %d", got, blamed)
	}

	// Back, the computer is usable again. With default stickiness enabled, a
	// follow-up within the cache TTL stays on the server channel.
	pc.proxy.online(s.addr())
	eventually(t, "the computer online again", func() bool { return s.online(pc.id) })
	s.call(http.MethodPut, "/api/routing-policy", map[string]any{"sticky_ttl_sec": 300}, http.StatusOK, nil)
	upServer.Enqueue(fakeoai.Text("sticky server"))
	sticky := s.send(mark.Branch, preset, "sticky")
	stickyGot := s.follow(sticky.Exec, "").toEndBy(t, time.Now().Add(2*time.Minute))
	if end := stickyGot[len(stickyGot)-1]; end.Type != "RUN_FINISHED" || text(stickyGot) != "sticky server" {
		t.Fatalf("the sticky run ended with %s, text %q", end.Raw, text(stickyGot))
	}
	if n := len(upHome.ChatRequests()); n != 1 {
		t.Fatalf("the machine channel was called %d times during sticky window, want once", n)
	}
	if n := len(upServer.ChatRequests()); n != 3 {
		t.Fatalf("the server channel was called %d times, want three times", n)
	}

	// With stickiness disabled, the next run starts from the top of the chain,
	// on the computer's channel: the failed path blamed no channel.
	s.call(http.MethodPut, "/api/routing-policy", map[string]any{"sticky_ttl_sec": 0}, http.StatusOK, nil)
	upHome.Enqueue(fakeoai.Text("machine again"))
	again := s.send(mark.Branch, preset, "again")
	got := s.follow(again.Exec, "").toEndBy(t, time.Now().Add(2*time.Minute))
	if end := got[len(got)-1]; end.Type != "RUN_FINISHED" || text(got) != "machine again" {
		t.Fatalf("the next run ended with %s, text %q", end.Raw, text(got))
	}
	if n := len(upHome.ChatRequests()); n != 2 {
		t.Fatalf("the machine channel was called %d times, want twice", n)
	}
	if n := len(upServer.ChatRequests()); n != 3 {
		t.Fatalf("the server channel was called %d times, want three times", n)
	}
	if got := texts(s.history(mark.Branch)); got != "mark|marked|go|server reply|sticky|sticky server|again|machine again" {
		t.Fatalf("history = %q", got)
	}
}
