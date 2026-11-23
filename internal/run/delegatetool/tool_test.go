package delegatetool

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	runapp "github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
)

// agentParams is the public creation schema. Persisted continuation calls are still accepted.
const agentParams = `{"additionalProperties":false,"properties":{"agent_id":{"description":"ID of a saved agent to run as. Omit to use your own configuration.","type":"string"},"description":{"description":"A short (3-6 word) title for the task, shown as the sub-agent conversation's title. Required for a new sub-agent.","type":"string"},"fork":{"description":"Continue this conversation on a new branch instead of starting an empty one.","type":"boolean"},"prompt":{"description":"The complete task for the sub-agent, including any background it needs.","type":"string"},"run_in_background":{"description":"Start in the background immediately.","type":"boolean"}},"required":["description","prompt"],"type":"object"}`

// Keep the creation contract and the guidance on foreground/background delivery stable.
func TestCopyMatchesBaseline(t *testing.T) {
	info, err := Tool{}.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	js, err := info.ParamsOneOf.ToJSONSchema()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(js)
	var got, want any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(agentParams), &want); err != nil {
		t.Fatal(err)
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if info.Name != "Agent" || string(g) != string(w) {
		t.Fatalf("Agent %s params\n%s\nwant\n%s", info.Name, g, w)
	}
	for _, s := range []string{"Delegate a self-contained task to a sub-agent.", "Sub-agents nest at most 3 levels deep.",
		"saved agents listed in the conversation context.", "\n\nA task receipt means running, not success."} {
		if !strings.Contains(info.Desc, s) {
			t.Fatalf("description lacks %q", s)
		}
	}
	if strings.Contains(info.Desc, "Saved agents") || strings.Contains(info.Desc, "listed below") {
		t.Fatal("the static tool description must not list saved agents")
	}
}

// Tool.Info produces a static, deterministic CAS snapshot without dynamic
// preset listings.
func TestSnapshotIsStatic(t *testing.T) {
	info1, err := Tool{}.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	info2, err := Tool{}.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	s1, err := toolrt.SnapshotOf(info1, 1)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := toolrt.SnapshotOf(info2, 1)
	if err != nil {
		t.Fatal(err)
	}
	if s1.Hash == "" || s1.Hash != s2.Hash {
		t.Fatalf("snapshots differed: %q vs %q", s1.Hash, s2.Hash)
	}
}

// Old TestAgentToolRejectsInvalidCalls, TestBackgroundSubagentInvalidCallIsItsResult
// and TestAgentToolNeedsARun: invalid calls are refused with the old texts
// before anything is checked against the store.
func TestIntentRefusesInvalidCalls(t *testing.T) {
	for name, c := range map[string]struct {
		args string
		want error
	}{
		"agent_id with session_id": {`{"prompt":"p","agent_id":"x","session_id":"s"}`, runapp.ErrDelegateAgentSession},
		"fork with agent_id":       {`{"description":"x","prompt":"p","fork":true,"agent_id":"x"}`, runapp.ErrDelegateForkAgent},
		"fork with session_id":     {`{"description":"x","prompt":"p","fork":true,"session_id":"s"}`, runapp.ErrDelegateForkSession},
		"missing prompt":           {`{"description":"x","run_in_background":true}`, runapp.ErrDelegateNoPrompt},
		"blank prompt":             {`{"description":"x","prompt":"  "}`, runapp.ErrDelegateNoPrompt},
		"missing description":      {`{"prompt":"p"}`, runapp.ErrDelegateNoTitle},
		"outside a run":            {`{"description":"d","prompt":"p"}`, runapp.ErrDelegateOutsideRun},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New(runapp.NewDelegations(nil, nil)).Intent(context.Background(), toolrt.Scope{}, c.args)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
	if _, err := (Tool{}).Intent(context.Background(), toolrt.Scope{}, `{`); err == nil || !strings.HasPrefix(err.Error(), "invalid arguments") {
		t.Fatalf("bad JSON: %v", err)
	}
}

// Old TestBackgroundSubagentInvalidCallIsItsResult and
// TestAgentToolConcurrencyLimit's word-for-word check: a refused call's
// result, through the tool catalog, is the old {"error": msg} envelope.
func TestRefusalIsTheOldErrorEnvelope(t *testing.T) {
	cat, err := toolsapp.RegisterTools(context.Background(), toolsapp.Deps{}, []toolrt.Tool{New(runapp.NewDelegations(nil, nil))})
	if err != nil {
		t.Fatal(err)
	}
	o, err := cat.Execute(context.Background(), toolrt.Invocation{Name: Name,
		Scope: toolrt.Scope{Selection: tool.Selection{Mode: "agent", Groups: []string{"agent"}}},
		Args:  `{"description":"Bg","run_in_background":true}`})
	if err != nil || !o.IsError || o.Result == nil || len(o.Result.Parts) != 1 || o.Result.Parts[0].Text != `{"error":"prompt is required"}` {
		t.Fatalf("outcome %+v %v", o.Result, err)
	}
}
