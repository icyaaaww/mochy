package wire

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// upDeploy is a deployment whose own channel is up, serving the default
// model "up-model", so a request may name no model at all.
func upDeploy(up *fakeoai.Server) *DeployConfig {
	return &DeployConfig{DefaultModel: "up-model", Channels: []DeployChannel{{ID: "up", Name: "up", Format: "openai",
		BaseURL: up.URL(), Key: kernel.NewSecret("sk-up"), Models: []DeployBinding{{ID: "up-model"}}}}}
}

// upCall is one decoded upstream request: its messages and tool names.
type upCall struct {
	Model    string
	Messages []struct {
		Role    string `json:"role"`
		Content any    `json:"content"`
	}
	Tools []struct {
		Function struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"function"`
	}
}

func (c upCall) toolNames() []string {
	var out []string
	for _, t := range c.Tools {
		out = append(out, t.Function.Name)
	}
	return out
}

func (c upCall) roles() []string {
	var out []string
	for _, m := range c.Messages {
		out = append(out, m.Role)
	}
	return out
}

// lastCall decodes the upstream's last request.
func lastCall(t *testing.T, up *fakeoai.Server) upCall {
	t.Helper()
	rs := up.Requests()
	if len(rs) == 0 {
		t.Fatal("no upstream request")
	}
	var c upCall
	if err := json.Unmarshal(rs[len(rs)-1].Body, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// chatWith runs one new conversation with forwardedProps props to its end.
func (p *compatProc) chatWith(run string, props map[string]any) []frame {
	p.t.Helper()
	return p.openWith(run, props).rest()
}

// openWith starts one new conversation with forwardedProps props and
// returns its stream.
func (p *compatProc) openWith(run string, props map[string]any) *oldStream {
	p.t.Helper()
	b := map[string]any{"runId": run, "messages": []any{map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": "hello"}}}}}
	if props != nil {
		b["forwardedProps"] = props
	}
	return p.open(p.request(http.MethodPost, "/api/v1/chat", b))
}

// The request config reaches the model as the old system sent it (agent
// rows 12, 15, 35; old TestChatWithoutAgent_UsesDefault,
// TestAgentOnlySendsConfiguredSystemPrompt): an agent_config's prompt is the
// system message, unchanged by its selected skills, and its empty tools
// offer only the tools every run has: TaskStop, write_stdin and
// AskUserQuestion; agent mode alone is an empty agent config with the
// request's system_prompt; chat mode's system_prompt is the system message
// with no other tool and no skill (old buildAgent added those three in
// chat mode too); a request naming nothing is chat on the deployment's
// default model, and an empty prompt sends no system message. The
// deployment's agent defaults reach no run: they only seed a new
// configuration.
func TestCompatChatRequestConfig(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		up := fakeoai.New(t, fakeoai.Text("a"), fakeoai.Text("b"), fakeoai.Text("c"), fakeoai.Text("d"), fakeoai.Text("e"), fakeoai.Text("f"))
		dep := upDeploy(up)
		dep.Agent = DeployAgent{Instructions: "house rules", Thinking: "high"}
		p := newCompatProcWith(t, db, Options{Deploy: dep, SkillsDirs: skillsDir(t, map[string]string{"demo": "Demo skill."})})
		p.start()
		every := []string{"TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}
		everyAgent := []string{"Read", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}
		cases := []struct {
			name   string
			props  map[string]any
			system string // "" wants no system message
			tools  []string
		}{
			{"agent config", map[string]any{"mode": "agent", "system_prompt": "ignored",
				"agent_config": map[string]any{"system_prompt": "S", "tools": []any{}, "skills": []any{}}},
				"S", everyAgent},
			{"chat prompt", map[string]any{"mode": "chat", "system_prompt": "C"}, "C", every},
			{"nothing", nil, "", every},
			{"empty prompt", map[string]any{"mode": "agent", "agent_config": map[string]any{"system_prompt": "",
				"tools": []any{}, "skills": []any{}}}, "", everyAgent},
			{"agent mode alone", map[string]any{"mode": "agent", "system_prompt": "P"}, "P", everyAgent},
			{"prompt with skill", map[string]any{"mode": "agent", "agent_config": map[string]any{"system_prompt": "S",
				"tools": []any{}, "skills": []any{"demo"}}}, "S", []string{"Read", "activate_skill", "TaskStop", "write_stdin", "AskUserQuestion", "MonitorList", "MonitorOutput"}},
		}
		for i, c := range cases {
			fs := p.chatWith("run-cfg-"+string(rune('a'+i)), c.props)
			if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
				t.Fatalf("%s: ends %v %v", c.name, end.ev, types(fs))
			}
			got := lastCall(t, up)
			roles := []string{"user"}
			if c.system != "" {
				roles = []string{"system", "user"}
			}
			if c.name == "prompt with skill" {
				roles = append(roles, "user")
			}
			if !slices.Equal(got.roles(), roles) || !slices.Equal(got.toolNames(), c.tools) {
				t.Fatalf("%s: upstream roles %v tools %v, want %v %v", c.name, got.roles(), got.toolNames(), roles, c.tools)
			}
			if c.system != "" && got.Messages[0].Content != c.system {
				t.Fatalf("%s: system message %v, want %q", c.name, got.Messages[0].Content, c.system)
			}
			if c.name == "prompt with skill" {
				// The context snapshot is the first user message, ahead of the user's own.
				if envMsg := fmt.Sprint(got.Messages[1].Content); !strings.Contains(envMsg, "demo") || strings.Contains(envMsg, "space:/") {
					t.Fatalf("%s: expected skill snapshot message without space:/ guidance, got %q", c.name, envMsg)
				}
				if last := fmt.Sprint(got.Messages[2].Content); !strings.Contains(last, "hello") {
					t.Fatalf("%s: user message %q, want it after the snapshot", c.name, last)
				}
			}
		}
		if got := lastCall(t, up); got.Model != "up-model" {
			t.Fatalf("default model sent as %q", got.Model)
		}
	})
}

// A run whose agent_config selects a global skill is offered the static
// activate_skill tool while the conversation context Epoch lists the selected
// skill only (never a body or an unselected skill); activating it returns the
// wrapped body.
func TestCompatRunOffersSelectedSkill(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		dir := skillsDir(t, map[string]string{"demo": "Demo skill.", "other": "Unselected skill."})
		up := fakeoai.New(t, fakeoai.Reply{ToolCalls: []fakeoai.ToolCall{{ID: "c1", Name: "activate_skill",
			Arguments: `{"name":"demo"}`}}}, fakeoai.Text("done"))
		p := newCompatProcWith(t, db, Options{Deploy: upDeploy(up), SkillsDirs: dir})
		p.start()
		fs := p.chatWith("run-skill", map[string]any{"mode": "agent",
			"agent_config": map[string]any{"system_prompt": "", "tools": []any{}, "skills": []any{"demo"}}})
		if end := fs[len(fs)-1]; end.typ() != "RUN_FINISHED" {
			t.Fatalf("ends %v %v", end.ev, types(fs))
		}
		rs := up.Requests()
		if len(rs) != 2 {
			t.Fatalf("upstream calls %d, want 2", len(rs))
		}
		var first upCall
		if err := json.Unmarshal(rs[0].Body, &first); err != nil {
			t.Fatal(err)
		}
		var desc string
		for _, tl := range first.Tools {
			if tl.Function.Name == "activate_skill" {
				desc = tl.Function.Description
			}
		}
		if !strings.Contains(desc, "conversation context") || strings.Contains(desc, "demo") || strings.Contains(desc, "other") || strings.Contains(desc, "_BODY") {
			t.Fatalf("activate_skill description %q (tools %v), want static description pointing to conversation context", desc, first.toolNames())
		}
		var ctxText strings.Builder
		for _, m := range first.Messages {
			ctxText.WriteString(fmt.Sprint(m.Content))
		}
		if s := ctxText.String(); !strings.Contains(s, "demo") || !strings.Contains(s, "Demo skill.") ||
			strings.Contains(s, "other") || strings.Contains(s, "_BODY") {
			t.Fatalf("conversation context = %q, want selected skill summary only", s)
		}
		if last := lastCall(t, up); !strings.Contains(fmt.Sprint(last.Messages[len(last.Messages)-1].Content), `<skill_content name="demo">`) {
			t.Fatalf("activation result %v", last.Messages[len(last.Messages)-1])
		}
	})
}
