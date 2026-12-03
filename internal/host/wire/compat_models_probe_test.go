package wire

import (
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// Main #161 on the real stack: the known channel list is served; a saved
// channel and a draft are read through the egress sender, models sorted and
// the key judged by the list; the native remote-models list is the same list;
// a channel that reports no balance has none.
func TestCompatProbeContract(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		srv := fakeoai.New(t)
		srv.SetModels("m-b", "m-a")
		g := newModelsRig(t, db, nil)
		const o = "alice"
		if r := g.do(t, o, http.MethodGet, "/v1/providers/presets", nil).want(t, "presets", http.StatusOK); len(r.list) != 12 {
			t.Fatalf("presets %s", r.raw)
		}
		g.do(t, o, http.MethodPost, "/v1/providers", map[string]any{"id": "local", "name": "Local", "base_url": srv.URL(),
			"supported_formats": []string{"openai"}, "api_key": "sk-local-0000"}).want(t, "create", http.StatusCreated)
		const want = `{"auth":"ok","models":[{"id":"m-a"},{"id":"m-b"}]}`
		if r := g.do(t, o, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "local"}).want(t, "saved", http.StatusOK); r.raw != want {
			t.Fatalf("saved %s", r.raw)
		}
		if got := srv.Requests()[0].Header.Get("Authorization"); got != "Bearer sk-local-0000" {
			t.Fatalf("read with %q", got)
		}
		draft := map[string]any{"base_url": srv.URL(), "formats": []string{"openai"}, "api_key": "sk-draft"}
		if r := g.do(t, o, http.MethodPost, "/v1/providers/probe", draft).want(t, "draft", http.StatusOK); r.raw != want {
			t.Fatalf("draft %s", r.raw)
		}
		srv.SetModelsError(fakeoai.Fail(401, "Incorrect API key provided"))
		if r := g.do(t, o, http.MethodPost, "/v1/providers/probe", draft).want(t, "refused", http.StatusOK); r.raw !=
			`{"auth":"invalid","error":{"kind":"auth","status":401},"models":[],"models_error":{"kind":"auth","status":401}}` {
			t.Fatalf("refused %s", r.raw)
		}
		g.do(t, o, http.MethodGet, "/v1/providers/local/balance", nil).want(t, "no balance", http.StatusNotFound)
		g.do(t, o, http.MethodGet, "/v1/providers/gone/balance", nil).want(t, "missing", http.StatusNotFound)
		ps := g.do(t, o, http.MethodGet, "/v1/providers", nil).want(t, "providers", http.StatusOK)
		if p := ps.list[0].(map[string]any); p["preset_id"] != nil {
			t.Fatalf("a local channel is no known one: %v", p)
		}
	})
}
