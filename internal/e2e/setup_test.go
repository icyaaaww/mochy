//go:build e2e

package e2e

import (
	"net/http"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// upstreamModel is the model id fakeoai is asked for.
const upstreamModel = "fake-model"

// configure points the owner at up with the fixed e2e preset: an OpenAI
// channel, a catalog model bound to it, and a preset on that model.
func (c *client) configure(up *fakeoai.Server, toolGroups ...string) string {
	return c.configureAt(up, "e2e", toolGroups...)
}

// configureAt is configure for the preset id: the channel and the catalog
// model are named after it, so one client can hold several presets. Chat
// mode without tool groups, agent mode with them. The model takes text.
func (c *client) configureAt(up *fakeoai.Server, id string, toolGroups ...string) string {
	c.t.Helper()
	return c.configureIn(up, id, []string{"text"}, toolGroups...)
}

// configureIn is configureAt with a catalog model taking the input
// modalities in.
func (c *client) configureIn(up *fakeoai.Server, id string, in []string, toolGroups ...string) string {
	c.t.Helper()
	var ch struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, "/api/channels", map[string]any{
		"name": id, "base_url": up.URL(), "format": "openai",
		"location": map[string]any{"kind": "server"}, "key": map[string]any{"plain": "sk-" + id},
	}, http.StatusCreated, &ch)
	var m struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
	}
	c.call(http.MethodPost, "/api/catalog", map[string]any{
		"name": "Fake " + id, "capabilities": map[string]any{
			"in": in, "out": []string{"text"}, "context_window": 128000, "max_output": 8192,
		},
	}, http.StatusCreated, &m)
	c.call(http.MethodPost, "/api/catalog/"+m.ID+"/bind", map[string]any{
		"version": m.Version, "channel": ch.ID, "upstream": upstreamModel,
	}, http.StatusOK, nil)
	mode := "agent"
	if toolGroups == nil {
		mode, toolGroups = "chat", []string{}
	}
	var a struct {
		ID string `json:"id"`
	}
	c.call(http.MethodPost, "/api/agents", map[string]any{"id": id,
		"spec": map[string]any{"name": id, "instructions": "You are a test agent.", "model": m.ID,
			"mode": mode, "tool_groups": toolGroups, "skills": []string{}},
	}, http.StatusCreated, &a)
	return a.ID
}

// admission is the 202 body of every run admission.
type admission struct {
	Run    string `json:"run"`
	Exec   string `json:"exec"`
	Tree   string `json:"tree"`
	Branch string `json:"branch"`
	Queued bool   `json:"queued"`
}

func message(preset, text string) map[string]any {
	return map[string]any{"key": key(), "message": map[string]any{"content": text},
		"agent": map[string]any{"preset_id": preset}}
}

// newTree starts a tree with text as its first user message.
func (c *client) newTree(preset, text string) admission {
	c.t.Helper()
	var a admission
	c.call(http.MethodPost, "/api/trees", message(preset, text), http.StatusAccepted, &a)
	return a
}

// send posts text to branch.
func (c *client) send(branch, preset, text string) admission {
	c.t.Helper()
	var a admission
	c.call(http.MethodPost, "/api/branches/"+branch+"/messages", message(preset, text), http.StatusAccepted, &a)
	return a
}
