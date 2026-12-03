package wire

import (
	"net/http"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

func provider(id string, formats ...string) map[string]any {
	return map[string]any{"id": id, "name": "Provider " + id, "base_url": "https://" + id + ".example/v1",
		"supported_formats": formats, "api_key": "sk-" + id + "-0000"}
}

// Model row 64 at the HTTP layer: one provider serves one model under two
// upstream ids; a binding's formats are a subset of the provider's (422
// otherwise) and only they change; deleting one binding keeps the other.
func TestCompatBindings(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o, base = "alice", "/v1/providers/p-two/bindings"
		g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "m/two", "name": "Two"}).want(t, "model", http.StatusCreated)
		g.do(t, o, http.MethodPost, "/v1/providers", provider("p-two", "openai", "anthropic")).want(t, "provider", http.StatusCreated)
		for _, up := range []string{"up-a", "up-b"} {
			r := g.do(t, o, http.MethodPost, base, map[string]any{"model_id": "m/two", "override_api_id": up}).want(t, "bind "+up, http.StatusCreated)
			if r.raw != `{"model_id":"m/two","override_api_id":"`+up+`","supported_formats":[]}` {
				t.Fatalf("bind %s body %s", up, r.raw)
			}
		}
		r := g.do(t, o, http.MethodPost, base, map[string]any{"model_id": "m/two", "override_api_id": "up-b"}).want(t, "again", http.StatusConflict)
		if r.obj["error"] != "binding already exists" {
			t.Fatalf("again body %s", r.raw)
		}
		r = g.do(t, o, http.MethodPost, base, map[string]any{"model_id": "m/two", "supported_formats": []string{"google"}}).
			want(t, "not a subset", http.StatusUnprocessableEntity)
		if r.obj["error"] != "invalid_formats" {
			t.Fatalf("subset body %s", r.raw)
		}
		g.do(t, o, http.MethodPost, base, map[string]any{}).want(t, "no model_id", http.StatusBadRequest)
		g.do(t, o, http.MethodPost, "/v1/providers/nope/bindings", map[string]any{"model_id": "m/two"}).want(t, "no provider", http.StatusNotFound)
		r = g.do(t, o, http.MethodPost, base, map[string]any{"model_id": "nope"}).want(t, "model not in catalog", http.StatusCreated)
		if r.raw != `{"model_id":"nope","supported_formats":[]}` {
			t.Fatalf("model not in catalog body %s", r.raw)
		}
		g.do(t, o, http.MethodDelete, base+"/?override_api_id=nope", nil).want(t, "unbind model not in catalog", http.StatusNoContent)

		put := base + "/m%2Ftwo?override_api_id=up-b"
		r = g.do(t, o, http.MethodPut, put, map[string]any{"supported_formats": []string{"anthropic"}}).want(t, "formats", http.StatusOK)
		if r.raw != `{"model_id":"m/two","override_api_id":"up-b","supported_formats":["anthropic"]}` {
			t.Fatalf("formats body %s", r.raw)
		}
		g.do(t, o, http.MethodPut, put, map[string]any{"supported_formats": []string{"ollama"}}).want(t, "formats subset", http.StatusUnprocessableEntity)
		g.do(t, o, http.MethodPut, base+"/m%2Ftwo?override_api_id=nope", map[string]any{}).want(t, "unknown binding", http.StatusNotFound)
		bs := g.do(t, o, http.MethodGet, "/v1/providers", nil).find("p-two")["bindings"].([]any)
		if len(bs) != 2 {
			t.Fatalf("bindings %v", bs)
		}
		g.do(t, o, http.MethodDelete, base+"/m%2Ftwo?override_api_id=up-a", nil).want(t, "unbind up-a", http.StatusNoContent)
		g.do(t, o, http.MethodDelete, base+"/m%2Ftwo?override_api_id=up-a", nil).want(t, "unbind again", http.StatusNotFound)
		bs = g.do(t, o, http.MethodGet, "/v1/providers", nil).find("p-two")["bindings"].([]any)
		if len(bs) != 1 || bs[0].(map[string]any)["override_api_id"] != "up-b" {
			t.Fatalf("after unbind %v", bs)
		}
		g.do(t, o, http.MethodPost, base, map[string]any{"model_id": "m/two"}).want(t, "bind as itself", http.StatusCreated)
		if b := g.do(t, o, http.MethodGet, "/v1/providers", nil).find("p-two")["bindings"].([]any)[1].(map[string]any); b["override_api_id"] != nil {
			t.Fatalf("a binding under the model's own id has an override: %v", b)
		}
	})
}

// route is the hop list of model as provider ids.
func (g *modelsRig) route(t *testing.T, model string) []string {
	t.Helper()
	r := g.do(t, "alice", http.MethodGet, "/v1/models/"+model+"/route?client_executor_id=+e+&client_instance_id=t", nil).
		want(t, "route "+model, http.StatusOK)
	var out []string
	for _, h := range r.obj["hops"].([]any) {
		out = append(out, h.(map[string]any)["provider_id"].(string))
	}
	return out
}

// The route preview (old TestModelHandlerRoute, memory-1#62, model row 72):
// hops follow the global provider order, a model's enabled priority goes
// first, a machine provider whose machine is offline is shown unavailable
// with machine_unavailable, a keyless provider is not shown, and no
// channel is {"hops":[]}.
func TestCompatRoutePreview(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, nil)
		const o = "alice"
		g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "m", "name": "M"}).want(t, "model", http.StatusCreated)
		if r := g.do(t, o, http.MethodGet, "/v1/models/m/route", nil); r.raw != `{"hops":[]}` {
			t.Fatalf("unbound route %s", r.raw)
		}
		if r := g.do(t, o, http.MethodGet, "/v1/models/nope/route", nil); r.code != http.StatusOK || r.raw != `{"hops":[]}` {
			t.Fatalf("unknown model route %d %s", r.code, r.raw)
		}
		for _, p := range []string{"a", "b"} {
			g.do(t, o, http.MethodPost, "/v1/providers", provider(p, "openai")).want(t, "provider "+p, http.StatusCreated)
			g.do(t, o, http.MethodPost, "/v1/providers/"+p+"/bindings", map[string]any{"model_id": "m"}).want(t, "bind "+p, http.StatusCreated)
		}
		order := func(ids ...string) {
			g.do(t, o, http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": ids}).want(t, "reorder", http.StatusNoContent)
		}
		check := func(what string, want ...string) {
			t.Helper()
			if got := g.route(t, "m"); !slices.Equal(got, want) {
				t.Fatalf("%s: route %v, want %v", what, got, want)
			}
		}
		order("a", "b")
		check("global order", "a", "b")
		r := g.do(t, o, http.MethodGet, "/v1/models/m/route", nil)
		if r.raw != `{"hops":[{"provider_id":"a","provider_name":"Provider a","execution_mode":"server","available":true},`+
			`{"provider_id":"b","provider_name":"Provider b","execution_mode":"server","available":true}]}` {
			t.Fatalf("route body %s", r.raw)
		}
		prio := map[string]any{"provider_priority_enabled": true, "provider_priority": []any{map[string]any{"provider_id": "b", "api_model_id": ""}}}
		m := g.do(t, o, http.MethodPut, "/v1/models/m", prio).want(t, "priority", http.StatusOK)
		if pp := m.obj["provider_priority"].([]any); len(pp) != 1 || pp[0].(map[string]any)["provider_id"] != "b" {
			t.Fatalf("priority body %s", m.raw)
		}
		check("model priority", "b", "a")
		g.do(t, o, http.MethodPut, "/v1/models/m", map[string]any{"provider_priority_enabled": false}).want(t, "off", http.StatusOK)
		check("priority off", "a", "b")
		order("b", "a")
		check("reordered", "b", "a")
		g.do(t, o, http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": []string{"b"}}).want(t, "short reorder", http.StatusBadRequest)

		mid := g.machine(t, o, "m-route", false)
		g.do(t, o, http.MethodPost, "/v1/providers", machineProvider("pc", mid)).want(t, "machine provider", http.StatusCreated)
		g.do(t, o, http.MethodPost, "/v1/providers/pc/bindings", map[string]any{"model_id": "m"}).want(t, "bind pc", http.StatusCreated)
		order("pc", "b", "a")
		r = g.do(t, o, http.MethodGet, "/v1/models/m/route", nil)
		hop := r.obj["hops"].([]any)[0].(map[string]any)
		if hop["provider_id"] != "pc" || hop["execution_mode"] != "machine" || hop["available"] != false || hop["reason"] != "machine_unavailable" {
			t.Fatalf("offline machine hop %s", r.raw)
		}
		g.do(t, o, http.MethodPut, "/v1/providers/b", map[string]any{"api_key": ""}).want(t, "clear b", http.StatusOK)
		check("keyless b is not shown", "pc", "a")
		g.do(t, o, http.MethodDelete, "/v1/providers/a", nil).want(t, "delete a", http.StatusNoContent)
		check("deleted a goes with its bindings", "pc")
	})
}
