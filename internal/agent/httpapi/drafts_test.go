package httpapi_test

import "testing"

const draftSpec = `"spec":{"name":"Tuned","mode":"agent","model":"model-1"}`

func TestDraftLifecycle(t *testing.T) {
	h := newHandler(newMem())
	run(t, h, []step{
		{"get absent", "GET", "/trees/t1/agent-draft", "", 404, "draft_not_found"},
		{"bad tree", "GET", "/trees/a:b/agent-draft", "", 400, "bad_request"},
		{"unknown base", "PUT", "/trees/t1/agent-draft", `{"base":"nope","version":0,` + draftSpec + `}`, 404, "preset_not_found"},
		{"create", "PUT", "/trees/t1/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 200, ""},
		{"create again", "PUT", "/trees/t1/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 409, "conflict"},
		{"edit", "PUT", "/trees/t1/agent-draft", `{"version":1,` + draftSpec + `}`, 200, ""},
		{"stale edit", "PUT", "/trees/t1/agent-draft", `{"version":1,` + draftSpec + `}`, 409, "conflict"},
		{"get", "GET", "/trees/t1/agent-draft", "", 200, ""},
		{"stale discard", "DELETE", "/trees/t1/agent-draft?version=1", "", 409, "conflict"},
		{"discard", "DELETE", "/trees/t1/agent-draft?version=2", "", 204, ""},
		{"discard again", "DELETE", "/trees/t1/agent-draft?version=2", "", 404, "draft_not_found"},
	})
}

// Another owner's tree is answered as a missing one on every draft route,
// and a PUT there creates no draft: a draft is the caller's own, for a tree
// of their own.
func TestDraftOnATreeNotTheCallers(t *testing.T) {
	m := newMem()
	h := newHandler(m)
	run(t, h, []step{
		{"create on another owner's tree", "PUT", "/trees/bob/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 404, "tree_not_found"},
		{"edit on another owner's tree", "PUT", "/trees/bob/agent-draft", `{"version":1,` + draftSpec + `}`, 404, "tree_not_found"},
		{"create on a missing tree", "PUT", "/trees/t9/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 404, "tree_not_found"},
		{"get on another owner's tree", "GET", "/trees/bob/agent-draft", "", 404, "draft_not_found"},
		{"discard on another owner's tree", "DELETE", "/trees/bob/agent-draft?version=1", "", 404, "draft_not_found"},
		{"promote on another owner's tree", "POST", "/trees/bob/agent-draft/promote", `{"version":1}`, 404, "draft_not_found"},
	})
	if len(m.drafts) != 0 {
		t.Fatalf("refused requests wrote drafts %v", m.drafts)
	}
}

func TestDraftBody(t *testing.T) {
	h := newHandler(newMem())
	call(t, h, step{"create", "PUT", "/trees/t1/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 200, ""}, true)
	got := call(t, h, step{"get", "GET", "/trees/t1/agent-draft", "", 200, ""}, true)
	base := got["base"].(map[string]any)
	if got["tree"] != "t1" || got["version"] != 1.0 || base["kind"] != "builtin" || base["id"] != "builtin:agent" ||
		got["spec"].(map[string]any)["name"] != "Tuned" {
		t.Fatalf("draft = %v", got)
	}
}

func TestPromote(t *testing.T) {
	h := newHandler(newMem())
	run(t, h, []step{
		{"preset", "POST", "/agents", `{"id":"p1","spec":{"name":"Base","mode":"chat"}}`, 201, ""},
		{"draft on preset", "PUT", "/trees/t1/agent-draft", `{"base":"p1","version":0,` + draftSpec + `}`, 200, ""},
		{"stale promote", "POST", "/trees/t1/agent-draft/promote", `{"version":2}`, 409, "conflict"},
		{"promote", "POST", "/trees/t1/agent-draft/promote", `{"version":1}`, 200, ""},
		{"promote retry", "POST", "/trees/t1/agent-draft/promote", `{"version":1}`, 404, "draft_not_found"},
		{"draft on builtin", "PUT", "/trees/t2/agent-draft", `{"base":"builtin:agent","version":0,` + draftSpec + `}`, 200, ""},
		{"promote builtin", "POST", "/trees/t2/agent-draft/promote", `{"version":1}`, 409, "save_as_required"},
		{"save-as taken name", "POST", "/trees/t2/agent-draft/save-as", `{"version":1,"id":"p2","name":"Tuned"}`, 409, "name_taken"},
		{"save-as reserved", "POST", "/trees/t2/agent-draft/save-as", `{"version":1,"id":"builtin:x","name":"Mine"}`, 400, "reserved_id"},
		{"save-as", "POST", "/trees/t2/agent-draft/save-as", `{"version":1,"id":"p2","name":"Mine"}`, 201, ""},
		{"saved", "GET", "/agents/p2", "", 200, ""},
		{"save-as retry", "POST", "/trees/t2/agent-draft/save-as", `{"version":1,"id":"p2","name":"Mine"}`, 201, ""},
	})
	got := call(t, h, step{"promoted", "GET", "/agents/p1", "", 200, ""}, true)
	if got["version"] != 2.0 || got["spec"].(map[string]any)["name"] != "Tuned" {
		t.Fatalf("promoted preset = %v", got)
	}
}

func TestSkills(t *testing.T) {
	got := call(t, newHandler(newMem()), step{"list", "GET", "/skills", "", 200, ""}, true)
	sk, pr := got["skills"].([]any), got["problems"].([]any)
	if len(sk) != 1 || sk[0].(map[string]any)["name"] != "pdf" || sk[0].(map[string]any)["source"] != "global" {
		t.Fatalf("skills = %v", sk)
	}
	if len(pr) != 1 || pr[0].(map[string]any)["name"] != "broken" || pr[0].(map[string]any)["error"] == "" {
		t.Fatalf("problems = %v", pr)
	}
}
