//go:build e2e

package e2e

import (
	"path/filepath"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Port of TestRunAdmissionConcurrentRequestsCommitOneRun (code:chat#52,
// commits-3#84): racers post the same key and body at once in each mode.
// Every response names the same run (or receipt) and exactly one made it;
// the tree gains at most the one branch, the history holds the user
// message once and the upstream is called once. A post after completion
// replays the same ids with no new call; the same key with another body is
// 409. The store's row counts are asserted in run/app: e2e reads
// only what the server serves.
func TestAdmitSameKeyConcurrently(t *testing.T) {
	t.Parallel()
	for _, eng := range []engine{sqliteEngine, pgEngine} {
		t.Run(eng.name, func(t *testing.T) { admitSameKey(t, eng) })
	}
}

// admitScenario is one server over one store and a scripted upstream.
type admitScenario struct {
	t      *testing.T
	s      *proc
	up     *fakeoai.Server
	preset string
}

func admitSameKey(t *testing.T, eng engine) {
	up := fakeoai.New(t, fakeoai.Text("root answer"))
	s := startServer(t, "server", eng.dsn(t), filepath.Join(t.TempDir(), "state"))
	a := &admitScenario{t: t, s: s, up: up, preset: s.configure(up)}
	root := s.newTree(a.preset, "start")
	s.follow(root, "").toEnd(t)
	h := s.history(root.Branch)
	answer := h[len(h)-1].Body.ID

	t.Run("new tree", func(t *testing.T) {
		a.t = t
		got := a.ran("/api/trees", "", a.body("hello"), "new answer")
		if n := s.branches(got.Tree); n != 1 {
			t.Fatalf("new tree has %d branches, want 1", n)
		}
		a.history(got.Branch, "hello|new answer")
	})
	t.Run("send to an idle branch", func(t *testing.T) {
		a.t = t
		got := a.ran("/api/branches/"+root.Branch+"/messages", root.Tree, a.body("go"), "go answer")
		a.history(got.Branch, "start|root answer|go|go answer")
	})
	t.Run("fork", func(t *testing.T) {
		a.t = t
		got := a.ran("/api/trees/"+root.Tree+"/fork", root.Tree, a.forkBody(answer, "go right"), "right answer")
		a.history(got.Branch, "start|root answer|go right|right answer")
	})
	// Regenerate is a fork from the node before the user message, with it.
	t.Run("regenerate", func(t *testing.T) {
		a.t = t
		got := a.ran("/api/trees/"+root.Tree+"/fork", root.Tree, a.forkBody(answer, "go"), "go again")
		a.history(got.Branch, "start|root answer|go|go again")
	})
	t.Run("send to a busy branch", func(t *testing.T) { a.t = t; a.busySend() })
	t.Run("continue", func(t *testing.T) { a.t = t; a.continued() })
}

func (a *admitScenario) body(text string) map[string]any {
	m := message(a.preset, text)
	m["key"] = key()
	return m
}

func (a *admitScenario) forkBody(from, text string) map[string]any {
	m := a.body(text)
	m["from"] = from
	return m
}

func (a *admitScenario) history(branch, want string) {
	a.t.Helper()
	if got := texts(a.s.history(branch)); got != want {
		a.t.Fatalf("history of %s = %q, want %q", branch, got, want)
	}
}

// same checks that every racer got the same response and exactly one of
// them made it.
func (a *admitScenario) same(got []reply) reply {
	a.t.Helper()
	made := 0
	for i, r := range got {
		if r.admission != got[0].admission || r.Item != got[0].Item {
			a.t.Fatalf("racer %d got %+v, racer 0 %+v", i, r, got[0])
		}
		if !r.Replayed {
			made++
		}
	}
	if made != 1 {
		a.t.Fatalf("%d racers made the admission, want 1: %+v", made, got)
	}
	return got[0]
}
