package wire

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// newAgentsRig is the compat routes over the real stack built with opt.
func newAgentsRig(t *testing.T, db store.DB, opt Options) *modelsRig {
	t.Helper()
	plan := testPlan(t, hostdomain.BinaryServer, hostdomain.FormSingle, "")
	s, err := buildStack(t.Context(), db, testKeys(t), plan, catalogWith(nil), opt, "")
	if err != nil {
		t.Fatal(err)
	}
	return &modelsRig{s: s, h: s.compatAPI(func() bool { return false })}
}

// skillsDir writes one global skill per name with its description.
func skillsDir(t *testing.T, skills map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, desc := range skills {
		if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
		body := "---\nname: " + name + "\ndescription: " + desc + "\n---\n" + name + "_BODY\n"
		if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// The deployment's defaults on GET /agents (agent row 17; old
// TestAgentDefaultsOnlyIncludeAvailableToolsAndAreIndependent): unset tools
// are every switch this process offers (agent, the sub-agent tool, and s3,
// as the old server with an object store offered it, among them, as the
// old common agent had every tool), an explicit list keeps only
// the offered ones, [] is none; default_model is eino.default_model and
// runtime_config_supported is true; the old list has no built-ins.
func TestCompatAgentDefaults(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		for _, c := range []struct {
			name  string
			tools *[]string
			want  []string
		}{
			{"unset", nil, []string{"agent", "image", "runner", "s3", "web"}},
			{"explicit", &[]string{"runner", "s3", "agent"}, []string{"agent", "runner", "s3"}},
			{"none", &[]string{}, nil},
		} {
			deploy := difftestDeploy()
			deploy.Agent = DeployAgent{ToolGroups: c.tools, Instructions: "Be brief.", Thinking: "off"}
			g := newAgentsRig(t, db, Options{Deploy: deploy})
			r := g.do(t, "alice", http.MethodGet, "/v1/agents", nil).want(t, c.name, http.StatusOK)
			cfg := r.obj["default_config"].(map[string]any)
			if !slices.Equal(strs(cfg["tools"]), c.want) {
				t.Fatalf("%s: default tools %v, want %v", c.name, cfg["tools"], c.want)
			}
			if cfg["system_prompt"] != "Be brief." || cfg["thinking"] != "off" || cfg["model"] != "difftest-model" {
				t.Fatalf("%s: default_config %v", c.name, cfg)
			}
			if r.obj["default_model"] != "difftest-model" || r.obj["runtime_config_supported"] != true ||
				len(r.obj["agents"].([]any)) != 0 {
				t.Fatalf("%s: list %s", c.name, r.raw)
			}
			if got := strs(g.do(t, "alice", http.MethodGet, "/v1/registry/tools", nil).obj["tools"]); !slices.Equal(got, []string{"agent", "image", "runner", "s3", "web"}) {
				t.Fatalf("%s: registry %v", c.name, got)
			}
		}
	})
}

// The old agent handler over the real services: create (server id, 201,
// tools and skills checked against what this owner can use, name unique;
// thinking true reads back as the level "high" and false as "off", as old
// thinking.Level marshals),
// get, update and delete without a version, reorder (row 39: [] is 400,
// the list follows the order), and an owner sees only their own agents.
// created_at and updated_at are RFC 3339; an update keeps created_at.
func TestCompatAgentCRUD(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		dir := skillsDir(t, map[string]string{"review": "Review code."})
		g := newAgentsRig(t, db, Options{Deploy: difftestDeploy(), SkillsDirs: dir})
		const o = "alice"
		body := map[string]any{"name": "Coder", "description": "d", "system_prompt": "Write Go.", "model": "deepseek-v4-pro",
			"thinking": true, "tools": []string{"runner"}, "skills": []string{"review"}}
		a := g.do(t, o, http.MethodPost, "/v1/agents", body).want(t, "create", http.StatusCreated).obj
		id, _ := a["id"].(string)
		if len(id) < 7 || id[:6] != "agent_" || a["name"] != "Coder" || a["system_prompt"] != "Write Go." ||
			a["model"] != "deepseek-v4-pro" || !slices.Equal(strs(a["tools"]), []string{"runner"}) ||
			!slices.Equal(strs(a["skills"]), []string{"review"}) || a["thinking"] != "high" {
			t.Fatalf("created %v", a)
		}
		stamp := func(what string, v any) time.Time {
			t.Helper()
			s, _ := v.(string)
			at, err := time.Parse(time.RFC3339, s)
			if err != nil || at.IsZero() {
				t.Fatalf("%s %q: %v", what, s, err)
			}
			return at
		}
		created := stamp("created_at", a["created_at"])
		if stamp("updated_at", a["updated_at"]).Before(created) {
			t.Fatalf("created %v", a)
		}
		// An unknown model saves as given (old agent_handler.go:62-70 stores
		// req.Model unchecked); it fails at run admission instead.
		ghost := g.do(t, o, http.MethodPost, "/v1/agents", map[string]any{"name": "Ghost", "model": "ghost"}).want(t, "unknown model", http.StatusCreated).obj
		if ghost["model"] != "ghost" {
			t.Fatalf("unknown model reads back %v", ghost["model"])
		}
		g.do(t, o, http.MethodDelete, "/v1/agents/"+ghost["id"].(string), nil).want(t, "delete ghost", http.StatusNoContent)
		for name, bad := range map[string]map[string]any{
			"unknown tool: nope":     {"name": "x", "tools": []string{"nope"}},
			"unknown skill: missing": {"name": "x", "skills": []string{"missing"}},
			"name is required":       {"description": "no name"},
		} {
			if r := g.do(t, o, http.MethodPost, "/v1/agents", bad).want(t, name, http.StatusBadRequest); r.obj["error"] != name {
				t.Fatalf("%s: %s", name, r.raw)
			}
		}
		g.do(t, o, http.MethodPost, "/v1/agents", map[string]any{"name": "Coder"}).want(t, "same name", http.StatusConflict)
		b := g.do(t, o, http.MethodPost, "/v1/agents", map[string]any{"name": "Plain", "thinking": nil}).want(t, "second", http.StatusCreated).obj
		if b["thinking"] != nil || b["model"] != nil || b["tools"] != nil {
			t.Fatalf("plain agent %v", b)
		}
		bid := b["id"].(string)

		up := map[string]any{"name": "Coder 2", "system_prompt": "Write Rust.", "thinking": false, "tools": []string{}}
		u := g.do(t, o, http.MethodPut, "/v1/agents/"+id, up).want(t, "update without version", http.StatusOK).obj
		if u["name"] != "Coder 2" || u["thinking"] != "off" || u["tools"] != nil || u["model"] != nil ||
			!stamp("created_at", u["created_at"]).Equal(created) || stamp("updated_at", u["updated_at"]).Before(created) {
			t.Fatalf("updated %v", u)
		}
		g.do(t, o, http.MethodPut, "/v1/agents/"+id, up).want(t, "second update", http.StatusOK)
		if got := g.do(t, o, http.MethodGet, "/v1/agents/"+id, nil).want(t, "get", http.StatusOK).obj; got["system_prompt"] != "Write Rust." {
			t.Fatalf("get after update %v", got)
		}

		g.do(t, o, http.MethodPost, "/v1/agents/reorder", map[string]any{"ids": []string{}}).want(t, "reorder []", http.StatusBadRequest)
		g.do(t, o, http.MethodPost, "/v1/agents/reorder", map[string]any{"ids": []string{bid}}).want(t, "reorder partial", http.StatusBadRequest)
		g.do(t, o, http.MethodPost, "/v1/agents/reorder", map[string]any{"ids": []string{bid, id}}).want(t, "reorder", http.StatusNoContent)
		if ids := agentIDs(g.do(t, o, http.MethodGet, "/v1/agents", nil)); !slices.Equal(ids, []string{bid, id}) {
			t.Fatalf("list after reorder %v", ids)
		}
		if ids := agentIDs(g.do(t, "bob", http.MethodGet, "/v1/agents", nil)); len(ids) != 0 {
			t.Fatalf("bob sees %v", ids)
		}
		g.do(t, "bob", http.MethodGet, "/v1/agents/"+id, nil).want(t, "bob get", http.StatusNotFound)
		g.do(t, "bob", http.MethodDelete, "/v1/agents/"+id, nil).want(t, "bob delete", http.StatusNotFound)

		g.do(t, o, http.MethodDelete, "/v1/agents/"+id, nil).want(t, "delete without version", http.StatusNoContent)
		g.do(t, o, http.MethodGet, "/v1/agents/"+id, nil).want(t, "get deleted", http.StatusNotFound)
		g.do(t, o, http.MethodDelete, "/v1/agents/"+id, nil).want(t, "delete again", http.StatusNotFound)
		g.do(t, o, http.MethodPut, "/v1/agents/"+id, up).want(t, "update deleted", http.StatusNotFound)
		g.do(t, o, http.MethodGet, "/v1/agents/builtin:agent", nil).want(t, "built-in", http.StatusNotFound)
	})
}

func agentIDs(r reply) []string {
	var out []string
	for _, a := range r.obj["agents"].([]any) {
		out = append(out, a.(map[string]any)["id"].(string))
	}
	return out
}

// The skill routes: GET /registry/skills names and GET /skills the Tier 1
// catalog, in name order, from SKILLS_DIRS; a malformed SKILL.md is left
// out, not a failure; a skill whose name breaks the naming rule loads; one
// marked disable-model-invocation is named but not in the catalog (old
// SkillRegistry.List, Catalog).
func TestCompatSkills(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		dir := skillsDir(t, map[string]string{"zeta": "Last.", "alpha": "First."})
		if err := os.MkdirAll(filepath.Join(dir, "broken"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "broken", "SKILL.md"), []byte("no front matter"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, md := range map[string]string{
			"Mid":    "---\nname: Mid\ndescription: Off the naming rule.\n---\nb",
			"manual": "---\nname: manual\ndescription: Manual.\nmetadata:\n  disable-model-invocation: true\n---\nb",
		} {
			if err := os.MkdirAll(filepath.Join(dir, name), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(md), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		g := newAgentsRig(t, db, Options{SkillsDirs: dir})
		if got := strs(g.do(t, "alice", http.MethodGet, "/v1/registry/skills", nil).want(t, "registry", http.StatusOK).obj["skills"]); !slices.Equal(got, []string{"Mid", "alpha", "manual", "zeta"}) {
			t.Fatalf("registry skills %v", got)
		}
		r := g.do(t, "alice", http.MethodGet, "/v1/skills", nil).want(t, "catalog", http.StatusOK)
		if r.raw != `{"skills":[{"name":"Mid","description":"Off the naming rule."},{"name":"alpha","description":"First."},{"name":"zeta","description":"Last."}]}` {
			t.Fatalf("catalog %s", r.raw)
		}
	})
}
