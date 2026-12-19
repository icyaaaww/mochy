package wire

import (
	"net/http"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// The owner changes channels while a run is going, through the routes the
// old settings page uses, and the very next model call obeys: disabling the
// channel a round was served on sends the following round of the same run
// to the next one; a key saved on a channel is the key of its next
// request; enabling the channel again puts the next run back on top;
// reordering takes effect on the next run (old per-call re-resolution).
func TestChannelAdminMidSession(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		gate := fakeoai.NewGate()
		a := fakeoai.New(t,
			fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "c1", Name: "update_plan",
				Arguments: `{"todos":[{"content":"step","activeForm":"Stepping","status":"pending"}]}`}}, Hold: gate, HoldBefore: 1},
			fakeoai.Text("a, back on top"))
		b := fakeoai.New(t, fakeoai.Text("b, second round"), fakeoai.Text("b, rotated key"), fakeoai.Text("b, first after the reorder"))
		p := newCompatProc(t, db)
		p.start()
		for name, up := range map[string]*fakeoai.Server{"a": a, "b": b} {
			p.call(http.MethodPost, "/api/v1/providers", map[string]any{"id": name, "name": name, "base_url": up.URL(),
				"supported_formats": []string{"openai"}, "api_key": "sk-" + name + "-0000"}, http.StatusCreated, nil)
		}
		p.call(http.MethodPost, "/api/v1/models", map[string]any{"id": "m", "name": "M"}, http.StatusCreated, nil)
		for _, id := range []string{"a", "b"} {
			p.call(http.MethodPost, "/api/v1/providers/"+id+"/bindings", map[string]any{"model_id": "m"}, http.StatusCreated, nil)
		}
		order := func(ids ...string) {
			t.Helper()
			p.call(http.MethodPost, "/api/v1/providers/reorder", map[string]any{"ids": ids}, http.StatusNoContent, nil)
		}
		order("a", "b")
		agent := map[string]any{"model": "m", "mode": "agent",
			"agent_config": map[string]any{"system_prompt": "", "tools": []any{"todo"}, "skills": []any{}}}
		finished := func(what string, fs []frame) {
			t.Helper()
			if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
				t.Fatalf("%s ends %v: %v", what, end.ev, types(fs))
			}
		}
		served := func(what string, as, bs int) {
			t.Helper()
			if len(a.Requests()) != as || len(b.Requests()) != bs {
				t.Fatalf("%s: requests a=%d b=%d, want a=%d b=%d", what, len(a.Requests()), len(b.Requests()), as, bs)
			}
		}

		live := p.openWith("run-admin-1", agent)
		select {
		case <-gate.Reached():
		case <-time.After(10 * time.Second):
			t.Fatalf("channel a never reached; requests %d", len(a.Requests()))
		}
		p.call(http.MethodPut, "/api/v1/providers/a", map[string]any{"enabled": false}, http.StatusOK, nil)
		gate.Release()
		finished("the run whose top channel was disabled mid-run", live.rest())
		served("round two after disabling a", 1, 1)

		p.call(http.MethodPut, "/api/v1/providers/b", map[string]any{"api_key": "sk-b-rotated"}, http.StatusOK, nil)
		finished("run on the rotated key", p.chatWith("run-admin-2", map[string]any{"model": "m"}))
		served("run on the rotated key", 1, 2)
		if got := b.Requests()[1].Header.Get("Authorization"); got != "Bearer sk-b-rotated" {
			t.Fatalf("the request after the key was saved carried %q", got)
		}
		if got := b.Requests()[0].Header.Get("Authorization"); got != "Bearer sk-b-0000" {
			t.Fatalf("the earlier request carried %q", got)
		}

		p.call(http.MethodPut, "/api/v1/providers/a", map[string]any{"enabled": true}, http.StatusOK, nil)
		finished("run after enabling a", p.chatWith("run-admin-3", map[string]any{"model": "m"}))
		served("run after enabling a", 2, 2)

		order("b", "a")
		finished("run after the reorder", p.chatWith("run-admin-4", map[string]any{"model": "m"}))
		served("run after the reorder", 2, 3)
	})
}
