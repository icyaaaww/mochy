package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The native regenerate route is mounted: the owner reruns their branch's last
// user message on a new branch of the same tree, which the model answers
// once more without a second user message.
func TestRegenerateRoute(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("first"), fakeoai.Text("second"))
		p := newCompatProc(t, db)
		p.start()
		p.configure(up)
		a := p.send(p.chat("run-a", "", "hello"))

		var out struct {
			Tree, Branch string
		}
		p.call(http.MethodPost, "/api/branches/"+a.session+"/regenerate", map[string]any{"key": "g1"}, http.StatusAccepted, &out)
		if out.Tree != a.thread || out.Branch == "" || out.Branch == a.session {
			t.Fatalf("regenerate = %+v, want a new branch of tree %s", out, a.thread)
		}
		fs := p.open(p.request(http.MethodGet, sessions+out.Branch+"/events", nil)).rest()
		if len(fs) == 0 || fs[len(fs)-1].typ() != "RUN_FINISHED" {
			t.Fatalf("regenerated run = %v, want RUN_FINISHED last", types(fs))
		}
		var got []string
		for _, m := range p.history(out.Branch).Messages {
			got = append(got, m.Role+":"+m.Content)
		}
		if len(got) != 2 || got[0] != "user:hello" || got[1] != "assistant:second" {
			t.Fatalf("regenerated branch history = %v, want user:hello, assistant:second", got)
		}
	})
}
