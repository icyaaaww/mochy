package wire

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// difftestDeploy is the eino block difftest's oldsys writes.
func difftestDeploy() *DeployConfig {
	return &DeployConfig{DefaultModel: "difftest-model", Channels: []DeployChannel{{ID: "difftest", Name: "difftest",
		Format: "openai", BaseURL: "http://127.0.0.1:9/v1", Key: kernel.NewSecret("sk-deploy-secret-4242"),
		Models: []DeployBinding{{ID: "difftest-model"}}}}}
}

// The deployment config through the real stack: the old built-in catalog
// and providers, per owner. The deployment's channel and the model only it
// serves are routed to but, as in the old system, are not among the user's
// providers and catalog, so these routes neither list nor change them; the
// key never reaches a body.
func TestCompatDeployDefaults(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, difftestDeploy())
		for _, o := range []kernel.OwnerID{"alice", "bob"} {
			ids := g.do(t, o, http.MethodGet, "/v1/models", nil).want(t, "models", http.StatusOK).ids()
			if len(ids) != len(modelapp.DefaultCatalog(nil)) || ids[0] != "deepseek-v4-pro" || slices.Contains(ids, "difftest-model") {
				t.Fatalf("%s catalog %v", o, ids)
			}
		}
		const o = "alice"
		ids := g.do(t, o, http.MethodGet, "/v1/models", nil).ids()
		slices.Reverse(ids)
		g.do(t, o, http.MethodPost, "/v1/models/reorder", map[string]any{"ids": ids}).want(t, "reorder visible", http.StatusNoContent)
		if got := g.do(t, o, http.MethodGet, "/v1/models", nil).ids(); !slices.Equal(got, ids) {
			t.Fatalf("after reorder %v", got)
		}
		g.do(t, o, http.MethodPut, "/v1/models/difftest-model", map[string]any{"name": "x"}).want(t, "official model", http.StatusNotFound)
		g.do(t, o, http.MethodDelete, "/v1/models/difftest-model", nil).want(t, "official model", http.StatusNotFound)
		var bodies []string
		r := g.do(t, o, http.MethodGet, "/v1/providers", nil).want(t, "providers", http.StatusOK)
		if r.raw != noProviders {
			t.Fatalf("providers %s", r.raw)
		}
		r = g.do(t, o, http.MethodGet, "/v1/models/difftest-model/route", nil).want(t, "route", http.StatusOK)
		if r.raw != `{"hops":[{"provider_id":"managed:difftest","provider_name":"difftest","execution_mode":"server","available":true}]}` {
			t.Fatalf("deploy route %s", r.raw)
		}
		bodies = append(bodies, r.raw)
		g.do(t, o, http.MethodPost, "/v1/providers", provider("managed:difftest", "openai")).want(t, "reserved id", http.StatusConflict)
		for _, rq := range []struct{ method, path string }{
			{http.MethodPut, "/v1/providers/managed:difftest"}, {http.MethodDelete, "/v1/providers/managed:difftest"},
			{http.MethodPost, "/v1/providers/managed:difftest/bindings"},
			{http.MethodDelete, "/v1/providers/managed:difftest/bindings/difftest-model"},
		} {
			g.do(t, o, rq.method, rq.path, map[string]any{"model_id": "difftest-model"}).want(t, rq.method+" "+rq.path, http.StatusNotFound)
		}
		g.do(t, o, http.MethodPost, "/v1/providers", provider("mine", "openai")).want(t, "own provider", http.StatusCreated)
		g.do(t, o, http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": []string{"mine"}}).want(t, "reorder own", http.StatusNoContent)
		g.do(t, o, http.MethodPost, "/v1/providers/reorder", map[string]any{"ids": []string{}}).want(t, "reorder none", http.StatusBadRequest)
		r = g.do(t, o, http.MethodPost, "/v1/providers/reset", nil).want(t, "reset", http.StatusOK)
		if r.raw != noProviders {
			t.Fatalf("reset %s", r.raw)
		}
		if got := g.route(t, "difftest-model"); !slices.Equal(got, []string{"managed:difftest"}) {
			t.Fatalf("route after reset %v", got)
		}
		bodies = append(bodies, g.do(t, o, http.MethodGet, "/v1/models", nil).raw)
		for _, b := range bodies {
			if strings.Contains(b, "secret") {
				t.Fatalf("the deployment key leaked: %s", b)
			}
		}
		f := g.do(t, o, http.MethodGet, "/v1/request-formats", nil).want(t, "formats", http.StatusOK)
		if f.raw != `{"formats":["openai","openai-response","anthropic","google","ollama","newapi","openrouter"]}` {
			t.Fatalf("formats %s", f.raw)
		}
	})
}

// noProviders is the body of GET /v1/providers, and of a reset, for a
// deployment that configures no default_providers: since main #161 an
// owner starts with no channels of their own.
const noProviders = `[]`

// A deployment config that names an unknown format fails the build, so a
// wrong file stops the boot instead of serving a broken channel; the old
// name of the Responses format is not the format's name.
func TestDeployConfigRefusesBadFormat(t *testing.T) {
	t.Parallel()
	cfg := difftestDeploy()
	cfg.Channels[0].Format = "openai-response"
	if _, err := cfg.deployment(); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("deployment = %v, want ErrInvalidFormat", err)
	}
	cfg.Channels[0].Format = "openairesponses"
	if _, err := cfg.deployment(); err != nil {
		t.Fatalf("deployment of a Responses channel = %v", err)
	}
}

// Configured default_models replace the built-in catalog; a model only a
// deployment channel serves joins it as an official model.
func TestDeployConfigOwnCatalog(t *testing.T) {
	t.Parallel()
	cfg := &DeployConfig{DefaultModels: []DeployModel{{ID: "a", Name: "A", ContextWindow: 10}}, Channels: []DeployChannel{{ID: "c", Name: "c",
		Label: "官方", Format: "anthropic", Models: []DeployBinding{{ID: "a", APIModelID: "a-up"}, {ID: "b"}}}}}
	d, err := cfg.deployment()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range d.Defaults.EffectiveCatalog() {
		keys = append(keys, m.ID+"/"+m.Name)
	}
	if !slices.Equal(keys, []string{"a/A", "b/b"}) || !slices.Equal(d.OfficialModels, []string{"b"}) ||
		len(d.Channels) != 1 || d.Channels[0].Label != "官方" || d.Channels[0].Models[0].Upstream != "a-up" {
		t.Fatalf("deployment %+v", d)
	}
}

// Model rows 49 and 79 as s16 drives them: the built-in catalog carries its
// descriptions, a created model takes and edits one, and a created provider
// is the owner's first (main #161: no built-in providers).
func TestCompatBuiltinDescriptionsAndPositions(t *testing.T) {
	t.Parallel()
	matrix.One(t, Migrations(), func(t *testing.T, db store.DB) {
		g := newModelsRig(t, db, difftestDeploy())
		const o = "alice"
		if got := g.do(t, o, http.MethodGet, "/v1/models", nil).find("deepseek-v4-pro"); got["description"] != "Advanced reasoning model" {
			t.Fatalf("builtin %v", got)
		}
		r := g.do(t, o, http.MethodPost, "/v1/models", map[string]any{"id": "m-two", "name": "Two", "description": "d1"}).
			want(t, "create", http.StatusCreated)
		if r.obj["description"] != "d1" {
			t.Fatalf("create %s", r.raw)
		}
		g.do(t, o, http.MethodPut, "/v1/models/m-two", map[string]any{"name": "Two B"}).want(t, "rename", http.StatusOK)
		if got := g.do(t, o, http.MethodGet, "/v1/models", nil).find("m-two"); got["description"] != "d1" {
			t.Fatalf("a rename dropped the description: %v", got)
		}
		r = g.do(t, o, http.MethodPut, "/v1/models/m-two", map[string]any{"description": ""}).want(t, "clear", http.StatusOK)
		if r.obj["description"] != "" {
			t.Fatalf("clear %s", r.raw)
		}
		r = g.do(t, o, http.MethodPost, "/v1/providers", provider("p-two", "openai")).want(t, "create provider", http.StatusCreated)
		if r.obj["position"] != 0.0 {
			t.Fatalf("created provider %s", r.raw)
		}
		ids := []string{}
		for _, p := range g.do(t, o, http.MethodGet, "/v1/providers", nil).list {
			ids = append(ids, p.(map[string]any)["id"].(string))
		}
		if !slices.Equal(ids, []string{"p-two"}) {
			t.Fatalf("providers %v", ids)
		}
	})
}

// Configured default_providers replace the built-in ones and take the old
// format names; an unknown format fails the build.
func TestDeployConfigProviders(t *testing.T) {
	t.Parallel()
	cfg := difftestDeploy()
	cfg.DefaultProviders = []DeployProvider{{ID: "p", Name: "P", BaseURL: "https://p.example/v1",
		SupportedFormats: []string{"openai-response", "openrouter"}}}
	d, err := cfg.deployment()
	if err != nil {
		t.Fatal(err)
	}
	if ps := d.Defaults.Providers; len(ps) != 1 || !slices.Equal(ps[0].Formats, []domain.Format{"openairesponses", "openrouter"}) {
		t.Fatalf("providers %+v", ps)
	}
	cfg.DefaultProviders[0].SupportedFormats = []string{"soap"}
	if _, err := cfg.deployment(); !errors.Is(err, domain.ErrInvalidFormat) {
		t.Fatalf("deployment = %v, want ErrInvalidFormat", err)
	}
}
