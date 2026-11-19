package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/store"
)

type provider struct{ routes http.Handler }

func (provider) Authenticate(context.Context, *http.Request) (identity.External, error) {
	return identity.External{}, nil
}
func (provider) ID() string             { return "local" }
func (p provider) Routes() http.Handler { return p.routes }

func tag(name string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("X-MW", name)
			next.ServeHTTP(w, r)
		})
	}
}

func text(s string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(s)) })
}

func newHandler(ready bool, routes http.Handler) http.Handler {
	return New(Config{
		Ready: func() app.Readiness { return app.Readiness{Ready: ready, State: "serving"} },
		Caps: func() domain.Capabilities {
			return domain.Capabilities{Form: domain.FormDesktop, Identity: "local",
				Sandboxes: []domain.SandboxProviderID{"vm"}}
		},
		Identity: provider{routes: routes},
		Rest:     tag("rest"),
		Stream:   tag("stream"),
		Mounts: []Mount{
			{Pattern: "GET /api/x/", Handler: text("x")},
			{Pattern: "GET /v1/executions/{id}/events", Handler: text("sse"), Stream: true},
		},
	})
}

func TestRoutes(t *testing.T) {
	cases := []struct {
		name, method, path string
		ready              bool
		routes             http.Handler
		code               int
		body, mw           string
	}{
		{"livez always", "GET", "/livez", false, nil, 200, "", ""},
		{"readyz serving", "GET", "/readyz", true, nil, 200, "", ""},
		{"readyz not ready", "GET", "/readyz", false, nil, 503, "", ""},
		{"rest mount", "GET", "/api/x/1", true, nil, 200, "x", "rest"},
		{"stream mount", "GET", "/v1/executions/e1/events", true, nil, 200, "sse", "stream"},
		{"no ticket route", "POST", "/auth/ticket", true, nil, 404, "", ""},
		{"auth routes not bare", "GET", "/auth/login", true, text("auth"), 404, "", ""},
		{"no auth routes", "GET", "/auth/login", true, nil, 404, "", ""},
		{"no blob handler", "GET", "/blob/k", true, nil, 404, "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			newHandler(c.ready, c.routes).ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
			if rec.Code != c.code {
				t.Fatalf("code %d, want %d", rec.Code, c.code)
			}
			if c.body != "" && rec.Body.String() != c.body {
				t.Fatalf("body %q, want %q", rec.Body.String(), c.body)
			}
			if got := rec.Header().Get("X-MW"); got != c.mw {
				t.Fatalf("middleware %q, want %q", got, c.mw)
			}
		})
	}
}

func TestCapabilitiesDocument(t *testing.T) {
	rec := httptest.NewRecorder()
	newHandler(true, nil).ServeHTTP(rec, httptest.NewRequest("GET", "/capabilities", nil))
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["form"] != "desktop" || got["identity"] != "local" || rec.Header().Get("X-MW") != "" {
		t.Fatalf("capabilities %v (mw %q)", got, rec.Header().Get("X-MW"))
	}
	if sb, _ := got["sandboxes"].([]any); len(sb) != 1 || sb[0] != "vm" {
		t.Fatalf("sandboxes %v", got["sandboxes"])
	}
}

// /readyz reports the store's liveness beside the state, so a 503 in
// state serving reads as a store that stopped renewing.
func TestReadyzReportsStore(t *testing.T) {
	h := New(Config{
		Ready:    func() app.Readiness { return app.Readiness{State: "serving"} },
		Caps:     func() domain.Capabilities { return domain.Capabilities{} },
		Identity: provider{}, Rest: tag("rest"), Stream: tag("stream"),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 503 || got["state"] != "serving" || got["store_alive"] != false {
		t.Fatalf("readyz %d %v", rec.Code, got)
	}
}

// /readyz carries schema_ahead, a list empty when the database is level
// with the binary, and stays 200 when it is ahead.
func TestReadyzReportsSchemaAhead(t *testing.T) {
	for _, c := range []struct {
		ahead []store.SchemaAhead
		want  string
	}{
		{[]store.SchemaAhead{}, `[]`},
		{[]store.SchemaAhead{{Component: "run", Applied: 9, Known: 8}}, `[{"component":"run","applied":9,"known":8}]`},
	} {
		h := New(Config{
			Ready: func() app.Readiness {
				return app.Readiness{Ready: true, State: "serving", StoreAlive: true, SchemaAhead: c.ahead}
			},
			Caps:     func() domain.Capabilities { return domain.Capabilities{} },
			Identity: provider{}, Rest: tag("rest"), Stream: tag("stream"),
		})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
		var got map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if rec.Code != 200 || string(got["schema_ahead"]) != c.want {
			t.Errorf("readyz %d schema_ahead %s, want 200 %s", rec.Code, got["schema_ahead"], c.want)
		}
	}
}
