package scenario

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// Model is the one model both systems' channel serves.
const Model = "difftest-model"

// DefaultProviders is the deploy config's eino.default_providers both
// systems start with: the old system's built-in list when none is
// configured (910e189 internal/bootstrap/defaults.go builtinProviders).
// Main #161 dropped that fallback, so a new user's providers come from
// configuration alone; naming the list keeps both sides seeding the same.
func DefaultProviders() []any {
	return []any{
		map[string]any{"id": "aihubmix", "name": "AiHubMix", "base_url": "https://aihubmix.com/v1",
			"supported_formats": []any{"openai", "openai-response", "anthropic", "google"}},
		map[string]any{"id": "openrouter", "name": "OpenRouter", "base_url": "https://openrouter.ai/api/v1",
			"supported_formats": []any{"openrouter"}},
	}
}

// WebBackend is the deploy config's web block both systems start with
// when StartServer.Web is set: firecrawl at the fake upstream, which
// answers none of its routes, so no web call leaves the host.
func WebBackend(upstream string) map[string]any {
	return map[string]any{"provider": "firecrawl", "api_key": "difftest", "base_url": upstream}
}

// All lists the scenarios in run order.
func All() []Scenario {
	return []Scenario{SendNowEarly(), SendNowControl(), StopOffline(), SendDuringDrain(),
		PlainSend(), Stop(), Continue(), QueueWhileBusy(), AskAnswer(), ResumeDropped(),
		SessionList(), DeleteBranch(), Regenerate(), RootEditSwitch(),
		Preferences(), ImageMessage(), ModelsProviders(), WebSkills(), UpstreamFails(), InboxLong(), BranchLife(), NoticeLastCall(), ComputerSession()}
}

// Long lists the scenarios that take too long for the default run: make
// long runs them, and no other target does.
func Long() []Scenario { return []Scenario{LongSession()} }

// Every is All and Long: what the checks that only read the goldens cover.
func Every() []Scenario { return append(All(), Long()...) }

// ByName finds a scenario.
func ByName(name string) (Scenario, bool) {
	for _, s := range Every() {
		if s.Name == name {
			return s, true
		}
	}
	return Scenario{}, false
}

// ScriptHash is the hash of what the script does: the upstream replies and
// the steps. A golden recorded from one script compared against another is
// not a difference between the systems, so the golden records this and the
// harness refuses the comparison when it has moved.
func (s Scenario) ScriptHash() string {
	return hashOf(map[string]any{"upstream": s.Upstream, "steps": s.Steps})
}

// DeployHash is the hash of the deployment config the script starts its
// servers with: the shared catalog and channel, plus the per-server flags
// (machines, web backend, skills, drain budget, ask timeout). The blob
// directory is a path the harness picks per run, so it is not part of the
// config the script decides. Both systems write these same values, so one
// hash covers both.
func (s Scenario) DeployHash() string {
	var servers []map[string]any
	for _, st := range s.Steps {
		start, ok := st.(StartServer)
		if !ok {
			continue
		}
		cfg := map[string]any{"eino": EinoConfig("{{upstream}}", "x", nil)}
		if start.Machines {
			cfg["server"] = map[string]any{"base_url": "http://127.0.0.1"}
			cfg["machines"] = map[string]any{"enabled": true, "allow_unauthenticated_loopback": true}
		}
		if start.Web {
			cfg["web"] = WebBackend("{{upstream}}")
		}
		if len(start.Skills) > 0 {
			// The harness writes the skills into a directory it picks per
			// run and passes that path as the server's skills dir, so the
			// path is not part of the config the script decides.
			cfg["skills"] = map[string]any{"dirs": []any{"{{skills}}"}, "files": start.Skills}
		}
		if start.ShutdownBudget > 0 {
			cfg["shutdown_budget"] = start.ShutdownBudget.String()
		}
		if start.AskTimeout > 0 {
			cfg["ask_timeout_seconds"] = int(start.AskTimeout / time.Second)
		}
		servers = append(servers, map[string]any{"proc": start.Proc, "config": cfg})
	}
	return hashOf(servers)
}

// hashOf hashes v the way a golden stores it: encoding/json field order, so
// the same value always hashes the same.
func hashOf(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// chat is an old POST /v1/chat body for a new conversation. With machine
// set it mounts the paired computer and offers its tools and Agent.
func chat(run, text string, machine bool) map[string]any {
	tools := []any{}
	body := map[string]any{"runId": run, "messages": []any{userMessage(text)}}
	if machine {
		tools = []any{"runner", "agent"}
		body["machineId"] = "{{machine}}"
	}
	body["forwardedProps"] = map[string]any{"model": Model, "mode": "agent", "agent_config": map[string]any{"tools": tools}}
	return body
}

func userMessage(text string) map[string]any {
	return map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}
}

func call(name string, args map[string]any) fakeup.Call {
	raw, _ := json.Marshal(args)
	return fakeup.Call{Name: name, Args: string(raw)}
}

func text(t string) fakeup.Reply { return fakeup.Reply{Text: t} }

// useMachine is the round that focuses the mounted computer: exec runs in
// the focused environment, and without this round the old server would try
// a container.
func useMachine() fakeup.Reply {
	return fakeup.Reply{Calls: []fakeup.Call{call("use_environment", map[string]any{"environment_id": "{{machine}}"})}}
}

// spare answers wake runs the scenario does not script, so a late call is
// recorded instead of exhausting the lane.
func spare(n int) []fakeup.Reply {
	out := make([]fakeup.Reply, n)
	for i := range out {
		out[i] = text("spare answer")
	}
	return out
}

func get(name, proc, path string) HTTP {
	return HTTP{Name: name, Proc: proc, Method: http.MethodGet, Path: path}
}

const sec = time.Second
