package httpapi_test

import (
	"reflect"
	"testing"
)

func sectionsOf(t *testing.T, out map[string]any) any {
	t.Helper()
	spec, ok := out["spec"].(map[string]any)
	if !ok {
		t.Fatalf("no spec in %v", out)
	}
	return spec["memory_sections"]
}

// memory_sections is always written, [] for none. A save without it (or
// with null) keeps the stored sections, [] clears them, and a chat agent
// may name none.
func TestPresetMemorySections(t *testing.T) {
	h := newHandler(newMem())
	const base = `"name":"Pinned","mode":"agent","model":"model-1","tool_groups":["fs"]`
	steps := []struct {
		step
		want any
	}{
		{step{"create with sections", "POST", "/agents", `{"id":"p1","spec":{` + base + `,"memory_sections":["work","home"]}}`, 201, ""}, []any{"work", "home"}},
		{step{"update without the field keeps", "PUT", "/agents/p1", `{"version":1,"spec":{` + base + `}}`, 200, ""}, []any{"work", "home"}},
		{step{"update with null keeps", "PUT", "/agents/p1", `{"version":2,"spec":{` + base + `,"memory_sections":null}}`, 200, ""}, []any{"work", "home"}},
		{step{"update with [] clears", "PUT", "/agents/p1", `{"version":3,"spec":{` + base + `,"memory_sections":[]}}`, 200, ""}, []any{}},
		{step{"bad section", "PUT", "/agents/p1", `{"version":4,"spec":{` + base + `,"memory_sections":["a/b"]}}`, 400, "invalid_spec"}, nil},
		{step{"reserved section", "PUT", "/agents/p1", `{"version":4,"spec":{` + base + `,"memory_sections":["_global"]}}`, 400, "invalid_spec"}, nil},
		{step{"chat with sections", "POST", "/agents", `{"id":"p2","spec":{"name":"C","mode":"chat","memory_sections":["work"]}}`, 400, "mode_conflict"}, nil},
		{step{"chat without sections", "POST", "/agents", `{"id":"p3","spec":{"name":"C","mode":"chat"}}`, 201, ""}, []any{}},
	}
	for _, s := range steps {
		out := call(t, h, s.step, true)
		if s.want == nil {
			continue
		}
		if got := sectionsOf(t, out); !reflect.DeepEqual(got, s.want) {
			t.Fatalf("%s: memory_sections = %#v, want %#v", s.name, got, s.want)
		}
	}
	list := call(t, h, step{"list", "GET", "/agents", "", 200, ""}, true)
	for _, a := range list["agents"].([]any) {
		if got := sectionsOf(t, a.(map[string]any)); got == nil {
			t.Fatalf("agent %v lists memory_sections as null", a)
		}
	}
}

// A draft started without the field takes its base's sections.
func TestDraftMemorySections(t *testing.T) {
	h := newHandler(newMem())
	const base = `"name":"Pinned","mode":"agent","model":"model-1","tool_groups":["fs"]`
	call(t, h, step{"create", "POST", "/agents", `{"id":"p1","spec":{` + base + `,"memory_sections":["work"]}}`, 201, ""}, true)
	out := call(t, h, step{"draft", "PUT", "/trees/t1/agent-draft", `{"base":"p1","version":0,"spec":{` + base + `}}`, 200, ""}, true)
	if got := sectionsOf(t, out); !reflect.DeepEqual(got, []any{"work"}) {
		t.Fatalf("draft memory_sections = %#v", got)
	}
	out = call(t, h, step{"clear", "PUT", "/trees/t1/agent-draft", `{"version":1,"spec":{` + base + `,"memory_sections":[]}}`, 200, ""}, true)
	if got := sectionsOf(t, out); !reflect.DeepEqual(got, []any{}) {
		t.Fatalf("cleared draft memory_sections = %#v", got)
	}
}
