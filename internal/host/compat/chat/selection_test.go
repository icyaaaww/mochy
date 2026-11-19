package chat

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// The request config as old internal/service/chat.go resolveRunConfig
// reads it (agent rows 12, 15; commits-2#93): an agent_config is the whole
// config, its empty tools staying empty (the tools every run has need no
// group), and an old group this process lacks is dropped; a saved agent
// beside it in agent mode is kept as the agent the run is recorded as; chat mode
// takes only its prompt, and a saved agent in chat mode runs as a chat
// (old runtime_agent_test "chat disables capabilities"); agent mode alone
// is an empty agent config with the request's prompt; nothing chosen is
// chat, a continue choosing nothing keeps its config; a model key resolves
// to the catalog id.
func TestSelection(t *testing.T) {
	w := newWorld(t)
	w.models[0].Key = "difftest-model-key"
	d := &deps{models: fakeModels{w}, agents: kit.Agents{Groups: []string{"fs", "interaction", "shell", "todo"},
		ClientGroups: []string{"interaction"}}}
	cfg := func(prompt string, tools ...string) *agentConfig {
		return &agentConfig{SystemPrompt: prompt, Tools: append([]string{}, tools...), Skills: []string{}}
	}
	inline := func(prompt string, tools ...string) *runapp.AgentSelection {
		return &runapp.AgentSelection{Inline: &runapp.InlineAgent{Instructions: prompt, Tools: append([]string{}, tools...), Skills: []string{}}}
	}
	named := func(agent, prompt string, tools ...string) *runapp.AgentSelection {
		sel := inline(prompt, tools...)
		sel.PresetID = agent
		return sel
	}
	cases := []struct {
		name string
		rq   request
		want *runapp.AgentSelection
	}{
		{"empty tools", request{mode: "agent", config: cfg("S")}, inline("S")},
		{"old groups", request{mode: "agent", config: cfg("", "runner", "agent", "runner")}, inline("", "runner")},
		{"agent and config", request{agent: "p1", mode: "agent", config: cfg("S", "web")}, named("p1", "S", "web")},
		{"chat config", request{mode: "chat", config: cfg("C", "runner")}, &runapp.AgentSelection{SystemPrompt: "C"}},
		{"chat prompt", request{mode: "chat", systemPrompt: "P"}, &runapp.AgentSelection{SystemPrompt: "P"}},
		{"prompt only", request{systemPrompt: "P"}, &runapp.AgentSelection{SystemPrompt: "P"}},
		{"nothing", request{}, &runapp.AgentSelection{PresetID: "builtin:chat"}},
		{"chat", request{mode: "chat"}, &runapp.AgentSelection{PresetID: "builtin:chat"}},
		{"agent mode", request{mode: "agent", systemPrompt: "P"}, inline("P")},
		{"saved agent", request{agent: "p1", mode: "agent", systemPrompt: "ignored"}, &runapp.AgentSelection{PresetID: "p1"}},
		{"saved agent in chat", request{agent: "p1", mode: "chat", systemPrompt: "ignored"}, &runapp.AgentSelection{PresetID: "p1", Chat: true}},
		{"chat disables capabilities", request{agent: "p1", mode: "chat", model: "difftest-model-key", config: cfg("custom", "web")},
			&runapp.AgentSelection{SystemPrompt: "custom", Model: "mdl1"}},
		{"model key", request{model: "difftest-model-key"}, &runapp.AgentSelection{PresetID: "builtin:chat", Model: "mdl1"}},
		{"continue nothing", request{cont: true}, nil},
		{"continue chat", request{cont: true, mode: "chat"}, &runapp.AgentSelection{PresetID: "builtin:chat"}},
	}
	for _, c := range cases {
		got, err := d.selection(t.Context(), owner, c.rq)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v, want %+v", c.name, got, err, c.want)
			if got != nil && got.Inline != nil {
				t.Logf("%s inline: %+v", c.name, *got.Inline)
			}
		}
	}
}
