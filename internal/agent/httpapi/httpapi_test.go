package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/httpapi"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
)

func newHandler(m *mem) http.Handler {
	c := catalog{}
	mux := http.NewServeMux()
	httpapi.Register(mux, httpapi.UseCases{
		ListAgents:           app.NewListAgents(m),
		GetAgent:             app.NewGetAgent(m),
		CreatePreset:         app.NewCreatePreset(m, c, c, skills{}, userSkills{}),
		UpdatePreset:         app.NewUpdatePreset(m, c, c, skills{}, userSkills{}),
		PatchPresetOverrides: app.NewPatchPresetOverrides(m, c, skills{}, userSkills{}),
		DeletePreset:         app.NewDeletePreset(m),
		GetDraft:             app.NewGetDraft(m, m.Bind),
		EditDraft:            app.NewEditDraft(m, m, m, m.Bind, c, skills{}, userSkills{}),
		DiscardDraft:         app.NewDiscardDraft(m, m.Bind),
		PromoteDraft:         app.NewPromoteDraft(m, m.Bind, m, m),
		SaveDraftAs:          app.NewSaveDraftAs(m, m.Bind, m),
		ListSkills:           app.NewListSkills(skills{}, userSkills{}),

		ReorderPresets: app.NewReorderPresets(m),
	})
	return mux
}

var alice = kernel.Principal{Owner: "alice", Subject: "alice"}

// step is one request and the status and error code it must get.
type step struct {
	name, method, path, body string
	status                   int
	code                     string
}

func call(t *testing.T, h http.Handler, s step, authed bool) map[string]any {
	t.Helper()
	req := httptest.NewRequest(s.method, s.path, strings.NewReader(s.body))
	if authed {
		req = req.WithContext(identity.WithPrincipal(req.Context(), alice))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != s.status {
		t.Fatalf("%s: %s %s = %d %s, want %d", s.name, s.method, s.path, rec.Code, rec.Body, s.status)
	}
	var out map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s: body %q: %v", s.name, rec.Body, err)
		}
	}
	if s.code != "" && out["error"] != s.code {
		t.Fatalf("%s: error = %v, want %s", s.name, out["error"], s.code)
	}
	return out
}

func run(t *testing.T, h http.Handler, steps []step) {
	t.Helper()
	for _, s := range steps {
		call(t, h, s, true)
	}
}

const (
	agentSpec   = `"spec":{"name":"Coder","mode":"agent","model":"model-1","thinking":"high","tool_groups":["fs"],"skills":["pdf"]}`
	renamedSpec = `"spec":{"name":"Coder 2","mode":"agent"}`
)

func TestUnauthenticated(t *testing.T) {
	h := newHandler(newMem())
	for _, p := range []string{"/agents", "/skills", "/trees/t1/agent-draft"} {
		call(t, h, step{name: "no principal", method: "GET", path: p, status: 401, code: "unauthorized"}, false)
	}
}

func TestPresets(t *testing.T) {
	h := newHandler(newMem())
	run(t, h, []step{
		{"create", "POST", "/agents", `{"id":"p1",` + agentSpec + `}`, 201, ""},
		{"create retry", "POST", "/agents", `{"id":"p1",` + agentSpec + `}`, 201, ""},
		{"same id, other spec", "POST", "/agents", `{"id":"p1",` + renamedSpec + `}`, 409, "conflict"},
		{"name taken", "POST", "/agents", `{"id":"p2",` + agentSpec + `}`, 409, "name_taken"},
		{"reserved id", "POST", "/agents", `{"id":"builtin:x",` + renamedSpec + `}`, 400, "reserved_id"},
		{"invalid spec", "POST", "/agents", `{"id":"p3","spec":{"name":"","mode":"agent"}}`, 400, "invalid_spec"},
		{"chat with tools", "POST", "/agents", `{"id":"p3","spec":{"name":"C","mode":"chat","tool_groups":["fs"]}}`, 400, "mode_conflict"},
		{"unknown tool group", "POST", "/agents", `{"id":"p3","spec":{"name":"C","mode":"agent","tool_groups":["nope"]}}`, 400, "invalid_spec"},
		{"bad json", "POST", "/agents", `{`, 400, "bad_request"},
		{"unknown model", "POST", "/agents", `{"id":"p3","spec":{"name":"C","mode":"chat","model":"nope"}}`, 201, ""},
		{"get", "GET", "/agents/p1", "", 200, ""},
		{"get builtin", "GET", "/agents/builtin:chat", "", 200, ""},
		{"get missing", "GET", "/agents/nope", "", 404, "preset_not_found"},
		{"update", "PUT", "/agents/p1", `{"version":1,` + renamedSpec + `}`, 200, ""},
		{"stale update", "PUT", "/agents/p1", `{"version":1,` + renamedSpec + `}`, 409, "conflict"},
		{"update builtin", "PUT", "/agents/builtin:chat", `{"version":1,` + renamedSpec + `}`, 403, "builtin_read_only"},
		{"delete without version", "DELETE", "/agents/p1", "", 400, "bad_request"},
		{"stale delete", "DELETE", "/agents/p1?version=1", "", 409, "conflict"},
		{"delete builtin", "DELETE", "/agents/builtin:chat?version=1", "", 403, "builtin_read_only"},
		{"delete", "DELETE", "/agents/p1?version=2", "", 204, ""},
		{"get deleted", "GET", "/agents/p1", "", 404, "preset_not_found"},
	})
}

func TestPresetBodies(t *testing.T) {
	h := newHandler(newMem())
	got := call(t, h, step{"create", "POST", "/agents", `{"id":"p1",` + agentSpec + `}`, 201, ""}, true)
	spec := got["spec"].(map[string]any)
	if got["id"] != "p1" || got["kind"] != "user" || got["version"] != 1.0 || got["read_only"] != false ||
		spec["thinking"] != "high" || spec["skills"].([]any)[0] != "pdf" {
		t.Fatalf("created = %v", got)
	}
	list := call(t, h, step{"list", "GET", "/agents", "", 200, ""}, true)["agents"].([]any)
	first, last := list[0].(map[string]any), list[len(list)-1].(map[string]any)
	if first["kind"] != "builtin" || first["read_only"] != true || last["id"] != "p1" {
		t.Fatalf("list = %v, want built-ins first and p1 last", list)
	}

	// Preset with image_model round-trips image_model on create and get.
	imgBody := `{"id":"p-img","spec":{"name":"Artist","mode":"agent","model":"m1","image_model":"img-1","tool_groups":["fs"]}}`
	created := call(t, h, step{"create image preset", "POST", "/agents", imgBody, 201, ""}, true)
	if created["spec"].(map[string]any)["image_model"] != "img-1" {
		t.Fatalf("created image preset = %v", created)
	}
	fetched := call(t, h, step{"get image preset", "GET", "/agents/p-img", "", 200, ""}, true)
	if fetched["spec"].(map[string]any)["image_model"] != "img-1" {
		t.Fatalf("fetched image preset = %v", fetched)
	}
}

// Agent row 39: reorder takes every preset id; an empty or partial list is
// a 400, and the list then follows the order.
func TestReorder(t *testing.T) {
	h := newHandler(newMem())
	run(t, h, []step{
		{"create a", "POST", "/agents", `{"id":"a","spec":{"name":"Zed","mode":"chat"}}`, 201, ""},
		{"create b", "POST", "/agents", `{"id":"b","spec":{"name":"Amy","mode":"chat"}}`, 201, ""},
		{"empty", "POST", "/agents/reorder", `{"ids":[]}`, 400, "invalid_order"},
		{"missing ids", "POST", "/agents/reorder", `{}`, 400, "invalid_order"},
		{"partial", "POST", "/agents/reorder", `{"ids":["a"]}`, 400, "invalid_order"},
		{"bad json", "POST", "/agents/reorder", `{`, 400, "bad_request"},
		{"reorder", "POST", "/agents/reorder", `{"ids":["a","b"]}`, 204, ""},
	})
	out := call(t, h, step{name: "list", method: "GET", path: "/agents", status: 200}, true)
	var ids []string
	for _, a := range out["agents"].([]any) {
		ids = append(ids, a.(map[string]any)["id"].(string))
	}
	if got := strings.Join(ids[len(ids)-2:], ","); got != "a,b" {
		t.Fatalf("list order = %v", ids)
	}
	rec := httptest.NewRecorder()
	empty := http.NewServeMux()
	httpapi.Register(empty, httpapi.UseCases{})
	empty.ServeHTTP(rec, httptest.NewRequest("POST", "/agents/reorder", strings.NewReader(`{"ids":["a"]}`)))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("reorder without its use case = %d", rec.Code)
	}
}

func TestPatchPresetOverrides(t *testing.T) {
	m := newMem()
	h := newHandler(m)
	run(t, h, []step{
		{"create p1", "POST", "/agents", `{"id":"p1","spec":{"name":"Coder","description":"Writes Go","instructions":"Stay sharp.","mode":"agent","model":"model-1","image_model":"img-1","thinking":"high","tool_groups":["fs","web"],"skills":["pdf"]}}`, 201, ""},
		{"create p2", "POST", "/agents", `{"id":"p2","spec":{"name":"Other","mode":"agent"}}`, 201, ""},
		{"create chat", "POST", "/agents", `{"id":"p-chat","spec":{"name":"Chatty","instructions":"Chat only","mode":"chat"}}`, 201, ""},
	})

	// Partial PATCH updates only supplied whitelist fields and preserves instructions, description, mode.
	patched := call(t, h, step{
		name: "partial patch", method: "PATCH", path: "/agents/p1",
		body: `{"version":1,"model":"model-2","thinking":"off","tools":["web"]}`, status: 200,
	}, true)
	spec := patched["spec"].(map[string]any)
	if patched["version"] != 2.0 || spec["name"] != "Coder" || spec["description"] != "Writes Go" ||
		spec["instructions"] != "Stay sharp." || spec["mode"] != "agent" || spec["model"] != "model-2" ||
		spec["image_model"] != "img-1" || spec["thinking"] != "off" {
		t.Fatalf("partial patch = %v", patched)
	}
	if tools := spec["tool_groups"].([]any); len(tools) != 1 || tools[0] != "web" {
		t.Fatalf("partial patch tool_groups = %v", tools)
	}
	if sk := spec["skills"].([]any); len(sk) != 1 || sk[0] != "pdf" {
		t.Fatalf("partial patch skills = %v", sk)
	}

	// Explicit [] and "" clear tools, skills and image_model; optional name renames.
	cleared := call(t, h, step{
		name: "clear overrides and rename", method: "PATCH", path: "/agents/p1",
		body: `{"version":2,"name":"Coder Renamed","tools":[],"skills":[],"image_model":""}`, status: 200,
	}, true)
	cspec := cleared["spec"].(map[string]any)
	if cleared["version"] != 3.0 || cspec["name"] != "Coder Renamed" || cspec["description"] != "Writes Go" ||
		cspec["instructions"] != "Stay sharp." || cspec["mode"] != "agent" || cspec["model"] != "model-2" ||
		cspec["image_model"] != nil && cspec["image_model"] != "" {
		t.Fatalf("cleared patch = %v", cleared)
	}
	if len(cspec["tool_groups"].([]any)) != 0 || len(cspec["skills"].([]any)) != 0 {
		t.Fatalf("cleared tools/skills = %v / %v", cspec["tool_groups"], cspec["skills"])
	}

	// Strict rejection and error codes.
	run(t, h, []step{
		{"stale version", "PATCH", "/agents/p1", `{"version":2,"model":"model-3"}`, 409, "conflict"},
		{"empty patch", "PATCH", "/agents/p1", `{"version":3}`, 400, "bad_request"},
		{"all null patch", "PATCH", "/agents/p1", `{"version":3,"name":null,"model":null,"image_model":null,"thinking":null,"tools":null,"skills":null}`, 400, "bad_request"},
		{"missing version", "PATCH", "/agents/p1", `{"model":"model-3"}`, 400, "bad_request"},
		{"zero version", "PATCH", "/agents/p1", `{"version":0,"model":"model-3"}`, 400, "bad_request"},
		{"negative version", "PATCH", "/agents/p1", `{"version":-1,"model":"model-3"}`, 400, "bad_request"},
		{"unknown field instructions", "PATCH", "/agents/p1", `{"version":3,"instructions":"hack"}`, 400, "bad_request"},
		{"unknown field description", "PATCH", "/agents/p1", `{"version":3,"description":"hack"}`, 400, "bad_request"},
		{"unknown field mode", "PATCH", "/agents/p1", `{"version":3,"mode":"chat"}`, 400, "bad_request"},
		{"trailing json", "PATCH", "/agents/p1", `{"version":3}{"version":3}`, 400, "bad_request"},
		{"missing preset", "PATCH", "/agents/nope", `{"version":1,"model":"model-2"}`, 404, "preset_not_found"},
		{"builtin read-only", "PATCH", "/agents/builtin:agent", `{"version":1,"model":"model-2"}`, 403, "builtin_read_only"},
		{"duplicate name", "PATCH", "/agents/p1", `{"version":3,"name":"Other"}`, 409, "name_taken"},
		{"empty name", "PATCH", "/agents/p1", `{"version":3,"name":""}`, 400, "invalid_spec"},
		{"unknown tool group", "PATCH", "/agents/p1", `{"version":3,"tools":["nope"]}`, 400, "invalid_spec"},
		{"unknown skill", "PATCH", "/agents/p1", `{"version":3,"skills":["nope"]}`, 400, "unknown_skill"},
		{"chat mode conflict", "PATCH", "/agents/p-chat", `{"version":1,"tools":["web"]}`, 400, "mode_conflict"},
	})

	// Model and image_model client keys resolve to catalog IDs.
	modelCat := modelapp.NewCatalog(nil, nil, fakeModelListing{
		entries: []modelapp.ModelEntry{
			{ID: "mdl_chat", Key: "gpt-chat", Name: "GPT Chat", Scope: modeldomain.OwnerScope(alice.Owner)},
			{ID: "mdl_img", Key: "img-gen", Name: "Image Gen", Scope: modeldomain.OwnerScope(alice.Owner)},
		},
	})
	mux := http.NewServeMux()
	c := catalog{}
	httpapi.Register(mux, httpapi.UseCases{
		PatchPresetOverrides: app.NewPatchPresetOverrides(m, c, skills{}, userSkills{}),
		Models:               modelCat,
		ClientGroups:         []string{"interaction"},
	})
	resolved := call(t, mux, step{
		name: "resolve model keys", method: "PATCH", path: "/agents/p1",
		body: `{"version":3,"model":"gpt-chat","image_model":"img-gen","tools":["web"]}`, status: 200,
	}, true)
	rspec := resolved["spec"].(map[string]any)
	if rspec["model"] != "mdl_chat" || rspec["model_key"] != "gpt-chat" ||
		rspec["image_model"] != "mdl_img" || rspec["image_model_key"] != "img-gen" {
		t.Fatalf("resolved spec = %v", rspec)
	}
	var gotGroups []string
	for _, g := range rspec["tool_groups"].([]any) {
		gotGroups = append(gotGroups, g.(string))
	}
	if !slices.Equal(gotGroups, []string{"web"}) {
		t.Fatalf("resolved tool_groups = %v", gotGroups)
	}

	// Display names resolve identically via modelapp.FindModel.
	byName := call(t, mux, step{
		name: "resolve model names", method: "PATCH", path: "/agents/p1",
		body: `{"version":4,"model":"GPT Chat","image_model":"Image Gen"}`, status: 200,
	}, true)
	nspec := byName["spec"].(map[string]any)
	if nspec["model"] != "mdl_chat" || nspec["model_key"] != "gpt-chat" ||
		nspec["image_model"] != "mdl_img" || nspec["image_model_key"] != "img-gen" {
		t.Fatalf("resolved by name spec = %v", nspec)
	}
}
