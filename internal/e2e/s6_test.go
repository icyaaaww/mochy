//go:build e2e

package e2e

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

func TestS6ConcurrentBranches(t *testing.T) { s6(t, sqliteEngine) }

// s6: after a first exchange, the main branch and a fork from its answer
// both have a model call in flight at once. Each finishes with its own
// reply, and neither branch's history or upstream request sees the other.
// Then both are busy again and the user stops one: it ends stopped and is
// the only branch the list shows cancelled, the other finishes with its own
// reply as if nothing happened, and again neither request saw the other.
func s6(t *testing.T, eng engine) *transcript {
	left, right := fakeoai.NewGate(), fakeoai.NewGate()
	up := fakeoai.New(t, fakeoai.Text("root answer"),
		fakeoai.Reply{Content: []string{"left answer"}, Hold: left},
		fakeoai.Reply{Content: []string{"right answer"}, Hold: right})
	dir := t.TempDir()
	s := startServer(t, "server", eng.dsn(t), filepath.Join(dir, "state"))
	preset := s.configure(up)
	root := s.newTree(preset, "start")
	s.follow(root.Exec, "").toEnd(t)
	h := s.history(root.Branch)
	answer := h[len(h)-1].Body.ID

	// Ordered admission keeps the script deterministic: the left call
	// takes the second reply, the fork's call the third.
	l := s.send(root.Branch, preset, "go left")
	<-left.Reached()
	var r admission
	s.call(http.MethodPost, "/api/trees/"+root.Tree+"/fork",
		map[string]any{"from": answer, "key": key(), "message": map[string]any{"content": "go right"},
			"agent": map[string]any{"preset_id": preset}}, http.StatusAccepted, &r)
	<-right.Reached()
	if r.Tree != root.Tree || r.Branch == root.Branch {
		t.Fatalf("fork admission %+v, want a new branch of tree %s", r, root.Tree)
	}

	ls, rs := s.follow(l.Exec, ""), s.follow(r.Exec, "")
	right.Release()
	left.Release()
	lev, rev := ls.toEnd(t), rs.toEnd(t)
	for name, es := range map[string][]event{"left": lev, "right": rev} {
		if end := es[len(es)-1]; end.Type != "RUN_FINISHED" {
			t.Fatalf("%s ended with %s", name, end.Raw)
		}
		// One holder wrote the whole run: no takeover, nothing withdrawn.
		if gens := gensOf(es); len(gens) != 1 || !strings.Contains(types(es), "TEXT_MESSAGE_END") {
			t.Fatalf("%s: gens %v, events %s", name, gens, types(es))
		}
	}
	if got := text(lev); got != "left answer" {
		t.Fatalf("left text = %q", got)
	}
	if got := text(rev); got != "right answer" {
		t.Fatalf("right text = %q", got)
	}

	lh, rh := s.history(l.Branch), s.history(r.Branch)
	if got, want := texts(lh), "start|root answer|go left|left answer"; got != want {
		t.Fatalf("left history = %q, want %q", got, want)
	}
	if got, want := texts(rh), "start|root answer|go right|right answer"; got != want {
		t.Fatalf("right history = %q, want %q", got, want)
	}
	reqs := up.Requests()
	if b := string(reqs[1].Body); !strings.Contains(b, "go left") || strings.Contains(b, "go right") {
		t.Fatalf("left request saw the other branch: %s", b)
	}
	if b := string(reqs[2].Body); !strings.Contains(b, "go right") || strings.Contains(b, "go left") {
		t.Fatalf("right request saw the other branch: %s", b)
	}

	tr := newTranscript()
	tr.events("left", lev)
	tr.events("right", rev)
	tr.history("left", lh)
	tr.history("right", rh)
	stopOneOfTwo(t, s, preset, up, l.Branch, r.Branch, tr)
	return tr
}

// stopOneOfTwo is the second half of s6: both branches take another
// message, the left run is stopped by its key while both model calls are in
// flight, and the right run is let go afterwards.
func stopOneOfTwo(t *testing.T, s *proc, preset string, up *fakeoai.Server, left, right string, tr *transcript) {
	stopGate, keepGate := fakeoai.NewGate(), fakeoai.NewGate()
	up.Enqueue(held(stopGate, "par", "tial", "ly"), fakeoai.Reply{Content: []string{"kept answer"}, Hold: keepGate})
	before := len(up.Requests())
	stopMsg := message(preset, "stop this one")
	var sa admission
	s.call(http.MethodPost, "/api/branches/"+left+"/messages", stopMsg, http.StatusAccepted, &sa)
	reached(t, stopGate)
	ka := s.send(right, preset, "keep this one")
	reached(t, keepGate)
	stopSt, keepSt := s.follow(sa.Exec, ""), s.follow(ka.Exec, "")
	stopSt.until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })

	s.call(http.MethodPost, "/api/runs/stop", map[string]any{"key": stopMsg["key"]}, http.StatusNoContent, nil)
	stopped := stopSt.toEnd(t)
	keepGate.Release()
	kept := keepSt.toEnd(t)

	if end := stopped[len(stopped)-1]; end.Type != "RUN_FINISHED" {
		t.Fatalf("the stopped run ended with %s", end.Raw)
	}
	if end := kept[len(kept)-1]; end.Type != "RUN_FINISHED" || text(kept) != "kept answer" || len(gensOf(kept)) != 1 {
		t.Fatalf("the other run ended with %s, text %q, gens %v: the stop must not touch it", end.Raw, text(kept), gensOf(kept))
	}
	outcome := func(run string) string {
		var r struct {
			Outcome struct {
				Kind string `json:"kind"`
			} `json:"outcome"`
		}
		s.call(http.MethodGet, "/api/runs/"+run, nil, http.StatusOK, &r)
		return r.Outcome.Kind
	}
	if got, other := outcome(sa.Run), outcome(ka.Run); got != "stopped" || other == "stopped" {
		t.Fatalf("run outcomes: stopped one %q, other %q", got, other)
	}

	reqs := up.Requests()[before:]
	if len(reqs) != 2 {
		t.Fatalf("%d upstream calls for the two runs, want 2", len(reqs))
	}
	if b := string(reqs[0].Body); !strings.Contains(b, "stop this one") || strings.Contains(b, "keep this one") || strings.Contains(b, "go right") {
		t.Fatalf("the stopped branch's request saw the other: %s", b)
	}
	if b := string(reqs[1].Body); !strings.Contains(b, "keep this one") || strings.Contains(b, "stop this one") || strings.Contains(b, "go left") {
		t.Fatalf("the other branch's request saw the stopped one: %s", b)
	}
	if got, want := texts(s.history(right)), "start|root answer|go right|right answer|keep this one|kept answer"; got != want {
		t.Fatalf("the other branch's history = %q, want %q", got, want)
	}
	if got := texts(s.history(left)); !strings.HasPrefix(got, "start|root answer|go left|left answer|stop this one") ||
		strings.Contains(got, "keep this one") || strings.Contains(got, "kept answer") {
		t.Fatalf("the stopped branch's history = %q", got)
	}

	// The list agrees at once: the runs have ended, and only the stopped
	// one is cancelled.
	listed := s.activity()
	for name, b := range map[string]string{"stopped": left, "other": right} {
		if listed[b].Running || listed[b].ActiveRun != nil {
			t.Fatalf("the list still shows the %s branch running: %+v", name, listed[b])
		}
	}
	cancelled := 0
	for _, b := range listed {
		if b.LatestRun != nil && b.LatestRun.Status == "cancelled" {
			cancelled++
		}
	}
	if got, other := s.latest(t, left), s.latest(t, right); got != "cancelled" || other != "succeeded" || cancelled != 1 {
		t.Fatalf("the list says the stopped run %q, the other %q, %d cancelled; want cancelled, succeeded, 1", got, other, cancelled)
	}
	tr.events("kept", kept)
	tr.history("kept", s.history(right))
	tr.add("stopped run: RUN_FINISHED, outcome stopped, list cancelled; other run: list succeeded; %d cancelled in the list", cancelled)
}

func texts(es []entry) string {
	var ts []string
	for _, e := range es {
		ts = append(ts, e.text())
	}
	return strings.Join(ts, "|")
}

// gensOf is the set of lease gens in the cursors of es.
func gensOf(es []event) map[string]bool {
	gens := map[string]bool{}
	for _, e := range es {
		if g, _, ok := strings.Cut(e.ID, "."); ok {
			gens[g] = true
		}
	}
	return gens
}
