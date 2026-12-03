package wire

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Old TestModelHandlerContextWindow and model row 69 at the HTTP layer:
// context_window is kept when omitted, set, refused when negative (the
// stored value unchanged), and cleared by 0. code:model#74: id and name
// are required and a duplicate id is 409. The id may contain '/'.
func TestCompatModelCatalog(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o = "alice"
		m := g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "openai/gpt-x", "name": "M",
			"context_window": 200_000}).want(t, "create", http.StatusCreated)
		if m.obj["id"] != "openai/gpt-x" || m.obj["context_window"] != 200_000.0 || m.obj["position"] != 0.0 ||
			m.obj["description"] != "" || m.obj["provider_priority_enabled"] != false {
			t.Fatalf("create body %s", m.raw)
		}
		for _, tc := range []struct {
			name string
			body map[string]any
			code int
			text string
		}{
			{"duplicate id", map[string]any{"id": "openai/gpt-x", "name": "again"}, http.StatusConflict, "model already exists"},
			{"no id", map[string]any{"name": "x"}, http.StatusBadRequest, "id and name are required"},
			{"no name", map[string]any{"id": "x"}, http.StatusBadRequest, "id and name are required"},
			{"negative window", map[string]any{"id": "n", "name": "N", "context_window": -1}, http.StatusBadRequest,
				"context_window must not be negative"},
		} {
			r := g.do(t, o, http.MethodPost, "/v1/models", tc.body).want(t, tc.name, tc.code)
			if r.obj["error"] != tc.text {
				t.Errorf("%s: body %s", tc.name, r.raw)
			}
		}
		path := "/v1/models/openai%2Fgpt-x"
		steps := []struct {
			name   string
			body   map[string]any
			code   int
			window any
		}{
			{"partial update keeps the window", map[string]any{"name": "Renamed"}, http.StatusOK, 200_000.0},
			{"set", map[string]any{"context_window": 1_000_000}, http.StatusOK, 1_000_000.0},
			{"negative is refused", map[string]any{"context_window": -5}, http.StatusBadRequest, nil},
			{"0 clears", map[string]any{"context_window": 0}, http.StatusOK, nil},
		}
		for _, st := range steps {
			r := g.do(t, o, http.MethodPut, path, st.body).want(t, st.name, st.code)
			if st.code == http.StatusOK && r.obj["context_window"] != st.window {
				t.Fatalf("%s: body %s", st.name, r.raw)
			}
			if st.name == "negative is refused" {
				if got := g.do(t, o, http.MethodGet, "/v1/models", nil).find("openai/gpt-x"); got["context_window"] != 1_000_000.0 {
					t.Fatalf("a refused update changed the stored window: %v", got)
				}
			}
		}
		if got := g.do(t, o, http.MethodGet, "/v1/models", nil).find("openai/gpt-x"); got["name"] != "Renamed" {
			t.Fatalf("listed %v", got)
		}
		g.do(t, o, http.MethodPut, "/v1/models/nope", map[string]any{"name": "x"}).want(t, "update unknown", http.StatusNotFound)
		g.do(t, "bob", http.MethodPut, path, map[string]any{"name": "x"}).want(t, "someone else's", http.StatusNotFound)
	})
}

// Reorder takes exactly the owner's ids (code:model#74); positions follow
// it. Delete removes the model; a second delete is 404. Reset restores the
// deployment catalog.
func TestCompatModelReorderDeleteReset(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, &DeployConfig{DefaultModels: []DeployModel{{ID: "d1", Name: "D1"}, {ID: "d2", Name: "D2"}}})
		const o = "alice"
		g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "mine", "name": "Mine"}).want(t, "create", http.StatusCreated)
		ids := g.do(t, o, http.MethodGet, "/v1/models", nil).want(t, "list", http.StatusOK).ids()
		if !slices.Equal(ids, []string{"d1", "d2", "mine"}) {
			t.Fatalf("list %v", ids)
		}
		slices.Reverse(ids)
		g.do(t, o, http.MethodPost, "/v1/models/reorder", map[string]any{"ids": ids}).want(t, "reorder", http.StatusNoContent)
		after := g.do(t, o, http.MethodGet, "/v1/models", nil)
		if !slices.Equal(after.ids(), ids) || after.find("d1")["position"] != 2.0 {
			t.Fatalf("after reorder %s", after.raw)
		}
		for _, bad := range [][]string{{"mine", "d2"}, {"mine", "d2", "d1", "extra"}} {
			r := g.do(t, o, http.MethodPost, "/v1/models/reorder", map[string]any{"ids": bad}).want(t, "bad reorder", http.StatusBadRequest)
			if r.obj["error"] != "ids do not match existing models" {
				t.Fatalf("bad reorder body %s", r.raw)
			}
		}
		g.do(t, o, http.MethodDelete, "/v1/models/mine", nil).want(t, "delete", http.StatusNoContent)
		g.do(t, o, http.MethodDelete, "/v1/models/mine", nil).want(t, "delete again", http.StatusNotFound)
		reset := g.do(t, o, http.MethodPost, "/v1/models/reset", nil).want(t, "reset", http.StatusOK)
		if !slices.Equal(reset.ids(), []string{"d1", "d2"}) {
			t.Fatalf("reset %s", reset.raw)
		}
	})
}
