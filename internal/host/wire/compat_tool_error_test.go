package wire

import (
	"encoding/json"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// A failing tool's TOOL_CALL_RESULT is the old {"error": msg}, the only
// shape the old client reads as a failure (every result is status done),
// and the model reads the same text in the next round.
func TestCompatToolErrorIsTheErrorEnvelope(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "c1", Name: "update_plan",
			Arguments: `{"todos":[{"content":"","activeForm":"Doing","status":"pending"}]}`}}}, fakeoai.Text("done"))
		p := newCompatProcWith(t, db, Options{Deploy: upDeploy(up)})
		p.start()
		fs := p.chatWith("run-tool-error", map[string]any{"mode": "agent",
			"agent_config": map[string]any{"system_prompt": "", "tools": []any{"todo"}, "skills": []any{}}})
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("ends %v %v", end.ev, types(fs))
		}
		const want = `{"error":"todo[0]: content cannot be empty"}`
		var results []string
		for _, f := range fs {
			if f.typ() == "TOOL_CALL_RESULT" {
				s, _ := f.ev["content"].(string)
				results = append(results, s)
			}
		}
		if len(results) != 1 || results[0] != want {
			t.Fatalf("TOOL_CALL_RESULT contents %q, want [%s]", results, want)
		}
		var env map[string]any
		if err := json.Unmarshal([]byte(results[0]), &env); err != nil || len(env) != 1 || env["error"] == nil {
			t.Fatalf("result %q is not one {error} object: %v", results[0], err)
		}
		last := lastCall(t, up)
		if m := last.Messages[len(last.Messages)-1]; m.Role != "tool" || m.Content != want {
			t.Fatalf("the model read %v %q, want the envelope", m.Role, m.Content)
		}
	})
}
