package chat

import (
	"net/http"
	"testing"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// The old frontend sends thinking as a level word, which the run takes as
// it is, as old thinking.Parse did: auto overrides the preset's level
// (the model decides), true is high and false off; null and "" choose
// nothing. The model's ladder applies at routing (model/domain
// ResolveThinking, old Level.Within at the provider), not here.
func TestChatThinkingLevelWord(t *testing.T) {
	lv := func(s string) *kernel.ThinkingLevel { l := kernel.ThinkingLevel(s); return &l }
	for _, c := range []struct {
		model    string
		thinking any
		want     *kernel.ThinkingLevel
	}{
		{"difftest-model", "medium", lv("medium")},
		{"difftest-model", "high", lv("high")},
		{"difftest-model", "minimal", lv("minimal")},
		{"difftest-model", "off", lv("off")},
		{"difftest-model", "auto", lv("auto")},
		{"difftest-model", "", nil},
		{"difftest-model", nil, nil},
		{"difftest-model", "my-word", lv("my-word")},
		{"difftest-model", true, lv("high")},
		{"difftest-model", false, lv("off")},
		{"", "high", lv("high")},
		{"", "auto", lv("auto")},
		{"", "my-word", lv("my-word")},
		{"", false, lv("off")},
	} {
		w := newWorld(t)
		props := map[string]any{"mode": "agent", "thinking": c.thinking}
		if c.model != "" {
			props["model"] = c.model
		}
		rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r1", "messages": []any{userMessage("a")}, "forwardedProps": props})
		if len(w.admitted) != 1 {
			t.Fatalf("%q %v: not admitted: %d %s", c.model, c.thinking, rec.Code, rec.Body.String())
		}
		a, ok := w.admitted[0].(runapp.AdmitRunInput)
		if !ok || a.Agent == nil {
			t.Fatalf("%q %v: admitted %#v", c.model, c.thinking, w.admitted[0])
		}
		if got := a.Agent.Thinking; (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("%q %v: thinking = %v, want %v", c.model, c.thinking, deref(got), deref(c.want))
		}
	}
}

func deref(l *kernel.ThinkingLevel) any {
	if l == nil {
		return nil
	}
	return *l
}

// A thinking value the old Parse rejects is a bad request.
func TestChatThinkingRejects(t *testing.T) {
	for _, bad := range []any{"High", "a b", "abcdefghijklmnopqrstu", "+on", 3, map[string]any{}} {
		if err := (&request{}).props(map[string]any{"thinking": bad}); err == nil {
			t.Errorf("thinking %v accepted", bad)
		}
	}
}

// What reaches the model for the chat's thinking over a preset saved with
// high, on the ladder off/medium: the owners' rules, agent's override
// then model's ResolveThinking, as old thinking.Parse kept the word and
// Level.Within placed it at the provider. Auto is kept for the
// protocol to encode, not replaced by the preset's high.
func TestChatThinkingReachesModel(t *testing.T) {
	ladder := modeldomain.ThinkingSupport{Levels: []kernel.ThinkingLevel{"off", "medium"}, Default: "medium"}
	preset := agentdomain.PresetView{Spec: agentdomain.Spec{Thinking: kernel.ThinkingHigh}}
	for _, c := range []struct {
		thinking any
		want     kernel.ThinkingLevel
	}{
		{"auto", kernel.ThinkingAuto},
		{nil, "medium"},
		{"", "medium"},
		{true, "medium"},
		{false, "off"},
		{"minimal", "medium"},
		{"my-word", ""},
	} {
		var rq request
		if err := rq.props(map[string]any{"thinking": c.thinking}); err != nil {
			t.Fatal(err)
		}
		spec := agentdomain.Effective(preset, nil, agentdomain.RunOverrides{PresetOverrides: agentdomain.PresetOverrides{Thinking: rq.thinking}})
		if got := modeldomain.ResolveThinking(spec.Thinking, ladder); got != c.want {
			t.Errorf("thinking %v over a high preset sends %q, want %q", c.thinking, got, c.want)
		}
	}
}
