//go:build e2e

package e2e

import (
	"maps"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// observed is what the server shows of tree: its branch count and the
// upstream calls so far. An empty tree is one not created yet.
type observed struct{ branches, calls int }

func (a *admitScenario) observe(tree string) observed {
	a.t.Helper()
	o := observed{calls: chatCalls(a.up)}
	if tree != "" {
		o.branches = a.s.branches(tree)
	}
	return o
}

// replayed posts body once more after the fact: the same ids, replayed,
// and no new branch or upstream call.
func (a *admitScenario) replayed(path string, body any, first reply) {
	a.t.Helper()
	before := a.observe(first.Tree)
	var r reply
	a.s.call(http.MethodPost, path, body, http.StatusAccepted, &r)
	if r.admission != first.admission || r.Item != first.Item || !r.Replayed {
		a.t.Fatalf("re-post = %+v, want a replay of %+v", r, first)
	}
	if after := a.observe(first.Tree); after != before {
		a.t.Fatalf("re-post changed %+v to %+v", before, after)
	}
}

// conflicts posts body's key with another message: 409, nothing changed.
func (a *admitScenario) conflicts(path string, body map[string]any, tree string) {
	a.t.Helper()
	other := maps.Clone(body)
	other["message"] = map[string]any{"content": "another request"}
	before := a.observe(tree)
	if code, b := a.s.do(http.MethodPost, path, other); code != http.StatusConflict {
		a.t.Fatalf("same key, other body = %d %s, want 409", code, b)
	}
	if after := a.observe(tree); after != before {
		a.t.Fatalf("conflict changed %+v to %+v", before, after)
	}
}

// ran races an admission on tree ("" for a new one) that starts a run
// answered by answer; a fork adds one branch.
func (a *admitScenario) ran(path, tree string, body map[string]any, answer string) reply {
	a.t.Helper()
	a.up.Enqueue(fakeoai.Text(answer))
	before := a.observe(tree)
	got := a.same(a.s.race(path, body))
	if got.Queued || got.Run == "" || got.Item != "" {
		a.t.Fatalf("admission %+v, want a run", got)
	}
	if end := a.s.follow(got.admission, "").toEnd(a.t); end[len(end)-1].Type != "RUN_FINISHED" {
		a.t.Fatalf("run ended with %s", end[len(end)-1].Raw)
	}
	want := observed{branches: before.branches, calls: before.calls + 1}
	if _, fork := body["from"]; fork || tree == "" {
		want.branches++
	}
	if after := a.observe(got.Tree); after != want {
		a.t.Fatalf("after the race %+v, want %+v", after, want)
	}
	a.replayed(path, body, got)
	a.conflicts(path, body, got.Tree)
	return got
}

// busySend races a message to a branch whose run is still answering: one
// receipt, which the next run takes up.
func (a *admitScenario) busySend() {
	gate := fakeoai.NewGate()
	a.up.Enqueue(fakeoai.Text("first answer"), held(gate, "hel", "d ", "answer"), fakeoai.Text("queued answer"))
	tree := a.s.newTree(a.preset, "first")
	a.s.follow(tree, "").toEnd(a.t)
	before := a.observe(tree.Tree)
	hold := a.s.send(tree.Branch, a.preset, "hold")
	reached(a.t, gate)
	path, body := "/api/branches/"+tree.Branch+"/messages", a.body("later")
	got := a.same(a.s.race(path, body))
	if !got.Queued || got.Run != "" || got.Item == "" || got.Branch != tree.Branch {
		a.t.Fatalf("admission %+v, want a receipt on %s", got, tree.Branch)
	}
	gate.Release()
	a.s.follow(hold, "").toEnd(a.t)
	want := "first|first answer|hold|held answer|later|queued answer"
	eventually(a.t, "the queued message's answer", func() bool {
		return texts(a.s.history(tree.Branch)) == want
	})
	eventually(a.t, "the queued message's run to end", func() bool {
		var out struct {
			Runs []any `json:"runs"`
		}
		a.s.call(http.MethodGet, "/api/runs/active?tree="+tree.Tree, nil, http.StatusOK, &out)
		return len(out.Runs) == 0
	})
	if after, want := a.observe(tree.Tree), (observed{before.branches, before.calls + 2}); after != want {
		a.t.Fatalf("after the race %+v, want %+v (the held run and one run for the receipt)", after, want)
	}
	a.replayed(path, body, got)
	a.conflicts(path, body, tree.Tree)
}

// continued races a continue of a branch whose run the client stopped.
func (a *admitScenario) continued() {
	gate := fakeoai.NewGate()
	a.up.Enqueue(held(gate, "par", "tial", "ly"), fakeoai.Text("continued"))
	start := a.body("stop me")
	var tree reply
	a.s.call(http.MethodPost, "/api/trees", start, http.StatusAccepted, &tree)
	reached(a.t, gate)
	a.s.call(http.MethodPost, "/api/runs/stop", map[string]any{"key": start["key"]}, http.StatusNoContent, nil)
	a.s.follow(tree.admission, "").toEnd(a.t)
	before := a.observe(tree.Tree)
	path, body := "/api/branches/"+tree.Branch+"/continue", map[string]any{"key": key()}
	got := a.same(a.s.race(path, body))
	if got.Queued || got.Run == "" || got.Run == tree.Run || got.Branch != tree.Branch {
		a.t.Fatalf("admission %+v, want a new run on %s", got, tree.Branch)
	}
	if end := a.s.follow(got.admission, "").toEnd(a.t); end[len(end)-1].Type != "RUN_FINISHED" {
		a.t.Fatalf("run ended with %s", end[len(end)-1].Raw)
	}
	if after, want := a.observe(tree.Tree), (observed{before.branches, before.calls + 1}); after != want {
		a.t.Fatalf("after the race %+v, want %+v", after, want)
	}
	h := texts(a.s.history(tree.Branch))
	if !strings.HasPrefix(h, "stop me|") || strings.Count(h, "stop me") != 1 || !strings.HasSuffix(h, "continued") {
		a.t.Fatalf("history = %q, want one user message and the continued answer", h)
	}
	a.replayed(path, body, got)
}
