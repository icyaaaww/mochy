package wire

import (
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"testing"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	legacyapp "github.com/mochyai/mochy/internal/legacy/app"
	legacydomain "github.com/mochyai/mochy/internal/legacy/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// sealedOld is plain sealed as the old server sealed provider keys.
func sealedOld(t *testing.T, plain string) []byte {
	t.Helper()
	block, err := aes.NewCipher(oldKey32)
	if err != nil {
		t.Fatal(err)
	}
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	return gcm.Seal(nonce, nonce, []byte(plain), nil)
}

// TestImportForeignAgentsAndMachineChannels, on both engines: an imported
// reply shows the agent name the old history showed, its own agent's
// read now (a rename shows) and another's as it was, and the
// other agent is not in the owner's list. A machine channel is imported
// with no computer, its key, binding and place kept; routing
// skips it and the next channel serves.
func TestImportForeignAgentsAndMachineChannels(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("served"))
		old := legacyTree()
		old.messages[1].AgentID, old.messages[1].AgentName = "agent_mine", "Mine"
		old.messages[5].AgentID, old.messages[5].AgentName = "agent_common", "common"
		old.agents = []legacyapp.Agent{{ID: "agent_mine", Name: "Mine", SystemPrompt: "p"}}
		old.channels = legacyapp.Channels{
			Providers: []legacyapp.Provider{
				{ID: "lan", Name: "LAN", ExecutionMode: "machine", MachineID: "m-af3d6cdf", BaseURL: "http://192.168.1.20:11434/v1",
					Enabled: true, Formats: []string{"openai"}, Position: 0, SealedKey: sealedOld(t, "sk-lan-0000")},
				{ID: "own", Name: "Own", ExecutionMode: "server", BaseURL: up.URL(), Enabled: true, Formats: []string{"openai"},
					Position: 1, SealedKey: sealedOld(t, "sk-own-0000")}},
			Catalog:  []byte(`[{"id":"local-model","name":"Local Model"}]`),
			Bindings: []legacyapp.Binding{{Provider: "lan", Model: "local-model"}, {Provider: "own", Model: "local-model"}},
		}
		plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, legacydomain.RootKey(oldKey32))
		opt := Options{Deploy: upDeploy(up)}
		rep, err := importOld(t, db, plan, opt, old)
		if err != nil {
			t.Fatal(err)
		}
		if !rep.Clean() || rep.Providers != 2 || rep.Unbound != 1 || rep.Keys != 2 || rep.Agents != 1 {
			t.Fatalf("report %+v", rep)
		}
		p := newCompatProcPlan(t, db, opt, plan)
		p.start()
		p.call(http.MethodPut, "/api/v1/agents/agent_mine", map[string]any{"name": "Renamed", "system_prompt": "p"}, http.StatusOK, nil)
		var h struct {
			Messages []map[string]any `json:"messages"`
		}
		p.call(http.MethodGet, sessions+"session_main", nil, http.StatusOK, &h)
		if a := h.Messages[1]; a["agent_id"] != "agent_mine" || a["agent_name"] != "Renamed" {
			t.Fatalf("own agent's reply %v", a)
		}
		p.call(http.MethodGet, sessions+"session_alt", nil, http.StatusOK, &h)
		if a := h.Messages[1]; a["agent_id"] != "agent_common" || a["agent_name"] != "common" {
			t.Fatalf("another's agent's reply %v", a)
		}
		var agents struct {
			Agents []map[string]any `json:"agents"`
		}
		p.call(http.MethodGet, "/api/v1/agents", nil, http.StatusOK, &agents)
		if len(agents.Agents) != 1 || agents.Agents[0]["id"] != "agent_mine" {
			t.Fatalf("agents %v: the ownerless agent is not the owner's", agents.Agents)
		}
		var providers []map[string]any
		p.call(http.MethodGet, "/api/v1/providers", nil, http.StatusOK, &providers)
		if len(providers) != 2 || providers[0]["id"] != "lan" || providers[0]["execution_mode"] != "machine" ||
			providers[0]["machine_id"] != nil || providers[0]["has_api_key"] != true || len(providers[0]["bindings"].([]any)) != 1 ||
			providers[1]["id"] != "own" {
			t.Fatalf("providers %v", providers)
		}
		cont := p.chat("run-after", "session_alt", "more")
		cont["threadId"], cont["forwardedProps"] = "tree_old", map[string]any{"model": "local-model", "mode": "chat"}
		p.send(cont)
		rs := up.Requests()
		if last := rs[len(rs)-1]; last.Header.Get("Authorization") != "Bearer sk-own-0000" {
			t.Fatalf("served with %q, want the server channel's key", last.Header.Get("Authorization"))
		}
	})
}
