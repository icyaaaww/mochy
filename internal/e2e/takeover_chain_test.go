//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/testkit"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// cursor is the (gen, offset) of an event id "gen.offset".
func cursor(t *testing.T, id string) [2]int {
	t.Helper()
	var c [2]int
	if _, err := fmt.Sscanf(id, "%d.%d", &c[0], &c[1]); err != nil {
		t.Fatalf("event id %q: %v", id, err)
	}
	return c
}

// lastCursor is the id of the last event of es that moves the cursor.
func lastCursor(t *testing.T, es []event) string {
	t.Helper()
	for i := len(es) - 1; i >= 0; i-- {
		if es[i].ID != "" {
			return es[i].ID
		}
	}
	t.Fatalf("no event with an id in %s", types(es))
	return ""
}

// reached waits for the model call held by g to arrive.
func reached(t *testing.T, g *fakeoai.Gate) {
	t.Helper()
	select {
	case <-g.Reached():
	case <-time.After(bootTimeout):
		t.Fatal("the held model call never arrived")
	}
}

// streamingRound2 accepts the first piece of text of a gen above after:
// the holder that gen belongs to is streaming its reply.
func streamingRound2(t *testing.T, after int) func(event) bool {
	return func(e event) bool {
		return e.Type == "TEXT_MESSAGE_CONTENT" && e.ID != "" && gen(t, e.ID) > after
	}
}

// withoutKeptPartials is h without the pieces of dead holders. A holder's
// last piece may reach the store before it dies (the batcher flushes every
// 50 ms): it is then kept for display, marked incomplete and superseded.
// Such an entry must be one of those and never a plain one.
func withoutKeptPartials(t *testing.T, h []entry) []entry {
	t.Helper()
	var final []entry
	for _, e := range h {
		var n struct {
			Body struct {
				Incomplete bool `json:"incomplete"`
				Superseded bool `json:"superseded"`
			} `json:"body"`
		}
		if err := json.Unmarshal(e.Raw, &n); err != nil {
			t.Fatal(err)
		}
		if n.Body.Superseded {
			if !n.Body.Incomplete {
				t.Fatalf("a kept partial is %+v with text %q, want it incomplete", n.Body, e.text())
			}
			continue
		}
		final = append(final, e)
	}
	return final
}

// One client follows a run through four holders, each of which dies a
// different death in the middle of the run's second round: SIGKILL, SIGTERM
// past the drain budget, and SIGSTOP until the lease expired. Round 1 (a
// tool call) is committed before the first death and is never asked again.
// Every new holder has the gen one higher and restarts round 2; the client
// resumes from the last cursor it saw each time as the web client does,
// and the cursors only move forward. What the client keeps is the last
// holder's reply once and the one tool result; the history holds that
// reply and nothing of the holders that died. The stopped holder, resumed after the last one had
// finished, is refused: history does not change (S4, S12).
func TestTakeoverChainResume(t *testing.T) {
	const ttl = 5 * time.Second
	flags := []string{"--lease-ttl", ttl.String(), "--drain-grace", "2s", "--drain-probe-delay", "0s"}
	dsn, dir := pgEngine.dsn(t), t.TempDir()
	var gates [3]*fakeoai.Gate
	replies := []fakeoai.Reply{todoCall("call_t1")}
	for k := range gates {
		gates[k] = fakeoai.NewGate()
		replies = append(replies, held(gates[k], fmt.Sprintf("h%d-a", k), fmt.Sprintf("h%d-b", k), fmt.Sprintf("h%d-c", k)))
	}
	replies = append(replies, fakeoai.Text("the last holder's reply"))
	up := fakeoai.New(t, replies...)
	boot := func(k int) *proc {
		return startServer(t, fmt.Sprintf("P%d", k), dsn, filepath.Join(dir, fmt.Sprint(k)), flags...)
	}

	p0 := boot(0)
	adm := p0.newTree(p0.configure(up, "todo"), "plan it")
	st := p0.follow(adm, "")
	seg0 := st.until(t, streamingRound2(t, 0))
	reached(t, gates[0])
	st.close()
	p0.kill()

	// P1 takes the run over, is told to stop, and cannot finish its call
	// within the drain budget: it exits past the deadline, leaving the run.
	p1 := boot(1)
	st = p1.resume(adm, lastCursor(t, seg0))
	seg1 := st.until(t, streamingRound2(t, gen(t, lastCursor(t, seg0))))
	reached(t, gates[1])
	st.close()
	p1.signal(syscall.SIGTERM)
	if code := exitCode(t, p1, bootTimeout); code != 1 {
		t.Fatalf("P1 exited %d after SIGTERM past the drain budget, want 1\n%s", code, p1.logs())
	}

	// P2 takes it over and is frozen with the call in flight.
	p2 := boot(2)
	st = p2.resume(adm, lastCursor(t, seg1))
	seg2 := st.until(t, streamingRound2(t, gen(t, lastCursor(t, seg1))))
	reached(t, gates[2])
	st.close()
	p2.signal(syscall.SIGSTOP)

	// P3 takes it over once P2's lease has lapsed and finishes the run.
	p3 := boot(3)
	seg3 := p3.resume(adm, lastCursor(t, seg2)).toEnd(t)
	if end := seg3[len(seg3)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("P3's stream ended with %s", end.Raw)
	}

	segs := [][]event{seg0, seg1, seg2, seg3}
	var all []event
	for _, s := range segs {
		all = append(all, s...)
	}
	// Every new holder has the gen one above the last seen and restarts
	// round 2: round 1 is committed, so its tool call is not made again.
	last := gen(t, lastCursor(t, seg0))
	for k, s := range segs[1:] {
		g := gen(t, lastCursor(t, s))
		if g != last+1 {
			t.Fatalf("P%d's gen = %d, want %d: %s", k+1, g, last+1, types(s))
		}
		for _, e := range s {
			if e.Type == "TOOL_CALL_START" && e.ID != "" && gen(t, e.ID) == g {
				t.Fatalf("P%d makes a tool call again: %s", k+1, types(s))
			}
		}
		last = g
	}
	// Every connection the client opened goes on right after the cursor its
	// RUN_STARTED names, and its cursors only move forward. A connection
	// that follows the round in progress names the cursor before the round,
	// so it replays the round from its start.
	prev := [2]int{-1, -1}
	for _, e := range all {
		if e.Type == "RUN_STARTED" {
			prev = [2]int{-1, -1}
			var from string
			if raw, ok := e.Metadata["mochy.resumeCursor"]; ok && json.Unmarshal(raw, &from) == nil {
				prev = cursor(t, from)
			}
			continue
		}
		if e.ID == "" {
			continue
		}
		c := cursor(t, e.ID)
		if c[0] < prev[0] || c[0] == prev[0] && c[1] <= prev[1] {
			t.Fatalf("cursor %s does not follow %d.%d", e.ID, prev[0], prev[1])
		}
		prev = c
	}
	// What the client keeps: the last holder's reply, and round 1's one
	// tool result, whichever stream brought it.
	if got := text(seg3); got != "the last holder's reply" {
		t.Fatalf("the client keeps %q", got)
	}
	results := map[string]bool{}
	for _, e := range all {
		if e.Type == "TOOL_CALL_RESULT" {
			results[e.ToolCallID] = true
		}
	}
	if len(results) != 1 || !results["call_t1"] {
		t.Fatalf("the client sees results of %v, want call_t1 only: %s", results, types(all))
	}
	sameCallIDs(t, all)

	h := p3.history(adm.Branch)
	final := withoutKeptPartials(t, h)
	if got := roles(final); got != "user assistant tool assistant" {
		t.Fatalf("history roles without the kept partials = %q", got)
	}
	if got := final[len(final)-1].text(); got != "the last holder's reply" {
		t.Fatalf("the run's reply = %q", got)
	}
	if got := texts(final); strings.Contains(got, "h0-") || strings.Contains(got, "h1-") || strings.Contains(got, "h2-") {
		t.Fatalf("history = %q: text of a holder that died is a plain entry", got)
	}
	// Round 1 was asked once; round 2 once per holder, always the same prompt.
	chat := up.ChatRequests()
	if len(chat) != 5 {
		t.Fatalf("upstream calls = %d, want 5: round 1 once, round 2 once per holder", len(chat))
	}
	for k, r := range chat[2:] {
		if !bytes.Equal(r.Body, chat[1].Body) {
			t.Fatalf("holder %d asked round 2 with another prompt:\n%s\nvs\n%s", k+1, r.Body, chat[1].Body)
		}
	}
	if !strings.Contains(string(chat[1].Body), `"tool_call_id":"call_t1"`) {
		t.Fatalf("round 2 lacks the tool result: %s", chat[1].Body)
	}

	// P2 thaws after the run ended: its reply arrives and its append is refused.
	p2.signal(syscall.SIGCONT)
	gates[2].Release()
	testkit.Eventually(t, "P2 to find its liveness row gone", bootTimeout, func() bool {
		return strings.Contains(p2.logs(), "store: process stopped")
	})
	p2.terminate()
	after := p3.history(adm.Branch)
	if len(after) != len(h) {
		t.Fatalf("history grew from %d to %d entries after the frozen holder thawed", len(h), len(after))
	}
	for i := range h {
		if !bytes.Equal(h[i].Raw, after[i].Raw) {
			t.Fatalf("history entry %d changed after the frozen holder thawed:\n%s\nvs\n%s", i, h[i].Raw, after[i].Raw)
		}
	}
}
