package agents

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

// oldAgent is the part of the old AgentResponse these tests read.
type oldAgent struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Model    string   `json:"model"`
	Thinking *string  `json:"thinking"`
	Tools    []string `json:"tools"`
	Skills   []string `json:"skills"`
}

func decodeAgent(t *testing.T, body string) oldAgent {
	t.Helper()
	var a oldAgent
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return a
}

// A model of no family: it has no thinking levels.
var plainModel = fakeModels{{ID: "mdl_1", Key: "my-model", Caps: modeldomain.Capabilities{}}}

// Old agent_handler.go:62-70 stores the request as given and the response
// writes it back (dto.go AgentResponse.Thinking is a thinking.Level): the
// level comes back as saved, whatever the model's ladder; a model the
// catalog lacks is kept by key; any non-empty name is taken.
func TestSaveReadsBackAsSaved(t *testing.T) {
	cases := []struct {
		name, body   string
		wantName     string
		wantModel    string
		wantThinking string
	}{
		{"low", `{"name":"a","model":"my-model","thinking":"low"}`, "a", "my-model", "low"},
		{"high on a model without levels", `{"name":"b","model":"my-model","thinking":"high"}`, "b", "my-model", "high"},
		{"auto", `{"name":"c","thinking":"auto"}`, "c", "", "auto"},
		{"minimal", `{"name":"d","thinking":"minimal"}`, "d", "", "minimal"},
		{"ladder word", `{"name":"e","thinking":"deep"}`, "e", "", "deep"},
		{"true is high", `{"name":"f","thinking":true}`, "f", "", "high"},
		{"model not in the catalog", `{"name":"g","model":"gone-model"}`, "g", "gone-model", ""},
		{"any name", `{"name":"C++ 助手 (Go) v1.2 写作✍️"}`, "C++ 助手 (Go) v1.2 写作✍️", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := server(newFakeAgents(), plainModel)
			code, body := call(t, h, "POST", "/v1/agents", c.body)
			if code != http.StatusCreated {
				t.Fatalf("create = %d %s", code, body)
			}
			id := decodeAgent(t, body).ID
			code, body = call(t, h, "GET", "/v1/agents/"+id, "")
			got := decodeAgent(t, body)
			thinking := ""
			if got.Thinking != nil {
				thinking = *got.Thinking
			}
			if code != http.StatusOK || got.Name != c.wantName || got.Model != c.wantModel || thinking != c.wantThinking {
				t.Fatalf("read back = %d %s", code, body)
			}
			if c.wantThinking == "" && !strings.Contains(body, `"thinking":null`) {
				t.Fatalf("unset thinking is not null: %s", body)
			}
		})
	}
}

// Old thinking.Parse refuses only what is no level word.
func TestSaveRefusesBadThinking(t *testing.T) {
	for _, bad := range []string{`"High"`, `"very deep"`, `7`} {
		code, body := call(t, server(newFakeAgents(), plainModel), "POST", "/v1/agents", `{"name":"a","thinking":`+bad+`}`)
		if code != http.StatusBadRequest || !strings.Contains(body, "thinking must be null, auto or a level") {
			t.Errorf("thinking %s = %d %s", bad, code, body)
		}
	}
	if code, body := call(t, server(newFakeAgents(), plainModel), "POST", "/v1/agents", `{"name":""}`); code != http.StatusBadRequest ||
		!strings.Contains(body, "name is required") {
		t.Errorf("empty name = %d %s", code, body)
	}
}

// The old system stored repeated tools and skills as they came; the compat
// layer keeps each once instead of refusing.
func TestSaveKeepsRepeatsOnce(t *testing.T) {
	f := newFakeAgents()
	f.skills = []domain.Skill{{Name: "pdf"}}
	code, body := call(t, server(f, plainModel), "POST", "/v1/agents", `{"name":"a","tools":["web","web"],"skills":["pdf","pdf"]}`)
	got := decodeAgent(t, body)
	if code != http.StatusCreated || !slices.Equal(got.Tools, []string{"web"}) || !slices.Equal(got.Skills, []string{"pdf"}) {
		t.Fatalf("create = %d %s", code, body)
	}
}

// Old internal/data agent writes carry no version: writes that race all
// succeed and the later one stays; however many concurrent writes land in
// between, none is refused with a conflict.
func TestUnversionedWritesLastWins(t *testing.T) {
	f := newFakeAgents()
	h := server(f, plainModel)
	_, body := call(t, h, "POST", "/v1/agents", `{"name":"a"}`)
	id := decodeAgent(t, body).ID
	f.conflicts = 5
	if code, body := call(t, h, "PUT", "/v1/agents/"+id, `{"name":"later","system_prompt":"x"}`); code != http.StatusOK ||
		decodeAgent(t, body).Name != "later" {
		t.Fatalf("update over concurrent writes = %d %s", code, body)
	}
	f.conflicts = 5
	if code, body := call(t, h, "DELETE", "/v1/agents/"+id, ""); code != http.StatusNoContent {
		t.Fatalf("delete over concurrent writes = %d %s", code, body)
	}
	if code, _ := call(t, h, "GET", "/v1/agents/"+id, ""); code != http.StatusNotFound {
		t.Fatalf("deleted agent = %d", code)
	}
}

// Old skill_handler.go getSkill: GET /v1/skills/{name} is the Tier 2
// detail; an unknown skill is 404 {error: skill not found}.
func TestSkillDetail(t *testing.T) {
	f := newFakeAgents()
	f.detail = map[domain.SkillName]agentapp.SkillDetail{"ops": {Name: "ops", Description: "d", Instruction: "run",
		BasePath: "/s/ops", License: "MIT", AllowedTools: []string{"Read"}, Resources: []string{"scripts/a"}}}
	h := server(f, plainModel)
	code, body := call(t, h, "GET", "/v1/skills/ops", "")
	want := `{"name":"ops","description":"d","instruction":"run","base_path":"/s/ops","license":"MIT","allowed_tools":["Read"],"resources":["scripts/a"]}`
	if code != http.StatusOK || strings.TrimSpace(body) != want {
		t.Fatalf("detail = %d %s", code, body)
	}
	if code, body := call(t, h, "GET", "/v1/skills/nope", ""); code != http.StatusNotFound || strings.TrimSpace(body) != `{"error":"skill not found"}` {
		t.Fatalf("unknown = %d %s", code, body)
	}
}

// Saving an agent that selects a global skill succeeds when the personal skill
// store fails to list, whereas a skill missing from the global catalog answers
// 500 instead of falsely claiming the skill is unknown.
func TestSaveAgentWithUserSkillStoreFailure(t *testing.T) {
	f := newFakeAgents()
	f.skills = []domain.Skill{{Name: "sql", Source: domain.SourceGlobal}}
	f.problems = []agentapp.SkillProblem{{Source: domain.SourceUser, Err: errors.New("s3 unavailable")}}
	h := server(f, plainModel)

	code, body := call(t, h, "POST", "/v1/agents", `{"name":"sql-helper","skills":["sql"]}`)
	if code != http.StatusCreated {
		t.Fatalf("create global skill agent with user store down = %d %s", code, body)
	}
	id := decodeAgent(t, body).ID

	code, body = call(t, h, "POST", "/v1/agents", `{"name":"private-helper","skills":["private"]}`)
	if code != http.StatusInternalServerError || strings.TrimSpace(body) != `{"error":"internal error"}` {
		t.Fatalf("create missing skill with user store down = %d %s, want 500", code, body)
	}
	code, body = call(t, h, "PUT", "/v1/agents/"+id, `{"name":"sql-helper","skills":["private"]}`)
	if code != http.StatusInternalServerError || strings.TrimSpace(body) != `{"error":"internal error"}` {
		t.Fatalf("update missing skill with user store down = %d %s, want 500", code, body)
	}

	f.problems = []agentapp.SkillProblem{{Source: domain.SourceUser, Name: "broken", Err: domain.ErrSkillManifest}}
	code, body = call(t, h, "POST", "/v1/agents", `{"name":"bad-skill","skills":["private"]}`)
	if code != http.StatusBadRequest || !strings.Contains(body, "unknown skill: private") {
		t.Fatalf("unknown skill with healthy listing = %d %s, want 400", code, body)
	}
}

// An old client knows no memory sections: the Spec it saves leaves them
// unset, which the update use case reads as "keep the agent's"
// (domain.KeepMemorySections), so saving from it loses none.
func TestSaveLeavesMemorySectionsUnset(t *testing.T) {
	f := newFakeAgents()
	h := server(f, plainModel)
	_, body := call(t, h, "POST", "/v1/agents", `{"name":"a"}`)
	id := decodeAgent(t, body).ID
	if code, body := call(t, h, "PUT", "/v1/agents/"+id, `{"name":"b","system_prompt":"x"}`); code != http.StatusOK {
		t.Fatalf("update = %d %s", code, body)
	}
	for _, s := range f.saved {
		if s.MemorySections != nil {
			t.Fatalf("compat save set memory sections %#v, want them unset", s.MemorySections)
		}
	}
	if len(f.saved) != 2 {
		t.Fatalf("saves = %d, want 2", len(f.saved))
	}
}
