package models

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type api struct {
	h http.Handler
	s *store
	d *deps
}

func newAPI(t *testing.T) *api {
	t.Helper()
	s := newStore(t)
	d := &deps{catalog: storeCatalog{s: s}, channels: storeChannels{s: s}, settings: storeSettings{s: s},
		officialModel: set(nil), log: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	d.register(mux)
	return &api{h: mux, s: s, d: d}
}

func (a *api) do(t *testing.T, method, path string, body any) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: "alice"}))
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec.Code, strings.TrimSpace(rec.Body.String())
}

func (a *api) expect(t *testing.T, method, path string, body any, code int) string {
	t.Helper()
	got, raw := a.do(t, method, path, body)
	if got != code {
		t.Fatalf("%s %s = %d %s, want %d", method, path, got, raw, code)
	}
	return raw
}

// bindings is the provider's "bindings" as listed.
func (a *api) bindings(t *testing.T) string {
	t.Helper()
	var list []struct {
		Bindings json.RawMessage `json:"bindings"`
	}
	if err := json.Unmarshal([]byte(a.expect(t, http.MethodGet, "/v1/providers", nil, http.StatusOK)), &list); err != nil || len(list) != 1 {
		t.Fatalf("providers: %v", err)
	}
	return string(list[0].Bindings)
}

const unlinkedPath = "/v1/providers/p/bindings/?override_api_id=vendor%2Fx"

// Old TestUnlinkedBindingLifecycle (main #154).
func TestUnlinkedBindingLifecycle(t *testing.T) {
	a := newAPI(t)
	unlinked := map[string]any{"model_id": "", "override_api_id": "vendor/x", "supported_formats": []string{"openai"}}
	if raw := a.expect(t, http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": ""}, http.StatusBadRequest); !strings.Contains(raw, "model_id or override_api_id is required") {
		t.Fatalf("empty body %s", raw)
	}
	a.expect(t, http.MethodPost, "/v1/providers/p/bindings", unlinked, http.StatusCreated)
	a.expect(t, http.MethodPost, "/v1/providers/p/bindings", unlinked, http.StatusConflict)
	if got := a.bindings(t); got != `[{"model_id":"","override_api_id":"vendor/x","supported_formats":["openai"]}]` {
		t.Fatalf("after add %s", got)
	}
	a.expect(t, http.MethodPut, unlinkedPath, map[string]any{"supported_formats": []string{"google"}}, http.StatusUnprocessableEntity)
	a.expect(t, http.MethodPut, unlinkedPath, map[string]any{"supported_formats": []string{"anthropic"}}, http.StatusOK)
	if got := a.bindings(t); got != `[{"model_id":"","override_api_id":"vendor/x","supported_formats":["anthropic"]}]` {
		t.Fatalf("after update %s", got)
	}
	// Neither a model nor an id addresses nothing.
	a.expect(t, http.MethodPut, "/v1/providers/p/bindings/", map[string]any{"supported_formats": []string{"openai"}}, http.StatusNotFound)
	a.expect(t, http.MethodDelete, "/v1/providers/p/bindings/", nil, http.StatusNotFound)
	a.expect(t, http.MethodDelete, unlinkedPath, nil, http.StatusNoContent)
	a.expect(t, http.MethodDelete, unlinkedPath, nil, http.StatusNotFound)
	if got := a.bindings(t); got != `[]` {
		t.Fatalf("after delete %s", got)
	}
}

// Old TestLinkedBindingRoutesBesideUnlinked: a linked binding sharing an
// unlinked id is addressed apart from it.
func TestLinkedBindingRoutesBesideUnlinked(t *testing.T) {
	a := newAPI(t)
	for _, b := range []map[string]any{
		{"model_id": "", "override_api_id": "vendor/x", "supported_formats": []string{"openai"}},
		{"model_id": "m", "override_api_id": "vendor/x", "supported_formats": []string{"openai"}},
		{"model_id": "plain", "supported_formats": []string{"openai"}},
	} {
		a.expect(t, http.MethodPost, "/v1/providers/p/bindings", b, http.StatusCreated)
	}
	formats := map[string]any{"supported_formats": []string{"anthropic"}}
	a.expect(t, http.MethodPut, "/v1/providers/p/bindings/m?override_api_id=vendor%2Fx", formats, http.StatusOK)
	a.expect(t, http.MethodPut, "/v1/providers/p/bindings/plain", formats, http.StatusOK)
	a.expect(t, http.MethodPut, "/v1/providers/p/bindings/missing", formats, http.StatusNotFound)
	want := `[{"model_id":"","override_api_id":"vendor/x","supported_formats":["openai"]},` +
		`{"model_id":"m","override_api_id":"vendor/x","supported_formats":["anthropic"]},` +
		`{"model_id":"plain","supported_formats":["anthropic"]}]`
	if got := a.bindings(t); got != want {
		t.Fatalf("after update %s\nwant %s", got, want)
	}
	a.expect(t, http.MethodDelete, "/v1/providers/p/bindings/m?override_api_id=vendor%2Fx", nil, http.StatusNoContent)
	a.expect(t, http.MethodDelete, "/v1/providers/p/bindings/plain", nil, http.StatusNoContent)
	if got := a.bindings(t); got != `[{"model_id":"","override_api_id":"vendor/x","supported_formats":["openai"]}]` {
		t.Fatalf("after delete %s", got)
	}
}

// Old addBinding checks only the provider and the format subset, not the
// model: an id the catalog lacks, as one only an official channel serves,
// is kept on the provider as its own upstream id.
func TestBindUnknownModel(t *testing.T) {
	a := newAPI(t)
	raw := a.expect(t, http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "later-model", "supported_formats": []string{"openai"}}, http.StatusCreated)
	if raw != `{"model_id":"later-model","supported_formats":["openai"]}` {
		t.Fatalf("created %s", raw)
	}
	if got := a.bindings(t); got != `[{"model_id":"","override_api_id":"later-model","supported_formats":["openai"]}]` {
		t.Fatalf("listed %s", got)
	}
	a.expect(t, http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "later-model"}, http.StatusConflict)
}

// previewRouter answers Preview with candidates, hops, or none, and records
// the branch argument passed by the handler.
type previewRouter struct {
	formats    []domain.Format
	hops       []modelapp.PreviewHop
	lastBranch *kernel.BranchID
}

func (p previewRouter) Preview(_ context.Context, _ kernel.OwnerID, _ domain.ModelID, branch kernel.BranchID, _ kernel.ThinkingLevel) (modelapp.Preview, error) {
	if p.lastBranch != nil {
		*p.lastBranch = branch
	}
	if len(p.formats) == 0 && len(p.hops) == 0 {
		return modelapp.Preview{}, domain.ErrNoCandidate
	}
	out := modelapp.Preview{Hops: p.hops}
	for _, f := range p.formats {
		out.Candidates = append(out.Candidates, modelapp.PreviewCandidate{Format: f})
	}
	return out, nil
}

func TestModelRouteSessionIDAndSticky(t *testing.T) {
	a := newAPI(t)
	var gotBranch kernel.BranchID
	a.d.router = previewRouter{
		lastBranch: &gotBranch,
		hops: []modelapp.PreviewHop{
			{Key: "b", Name: "Backup", Location: domain.Location{Kind: egressdomain.LocationServer}, Available: true, Sticky: true, StickyExpiresInMs: 120000},
			{Key: "a", Name: "Primary", Location: domain.Location{Kind: egressdomain.LocationServer}, Available: true},
		},
	}

	raw := a.expect(t, http.MethodGet, "/v1/models/m/route?session_id=br_123", nil, http.StatusOK)
	if gotBranch != "br_123" {
		t.Fatalf("branch = %q, want br_123", gotBranch)
	}
	want := `{"hops":[{"provider_id":"b","provider_name":"Backup","execution_mode":"server","available":true,"sticky":true,"sticky_expires_in_ms":120000},` +
		`{"provider_id":"a","provider_name":"Primary","execution_mode":"server","available":true}]}`
	if raw != want {
		t.Fatalf("route with session_id = %s\nwant %s", raw, want)
	}

	// Invalid/temporary session_id degrades silently to empty branch without error.
	gotBranch = "sentinel"
	a.expect(t, http.MethodGet, "/v1/models/m/route?session_id=bad%20id!", nil, http.StatusOK)
	if gotBranch != "" {
		t.Fatalf("invalid session_id passed branch %q, want empty", gotBranch)
	}

	// Omitting session_id passes empty branch and omits sticky and sticky_expires_in_ms when false.
	a.d.router = previewRouter{
		lastBranch: &gotBranch,
		hops: []modelapp.PreviewHop{
			{Key: "a", Name: "Primary", Location: domain.Location{Kind: egressdomain.LocationServer}, Available: true},
		},
	}
	gotBranch = "sentinel"
	raw = a.expect(t, http.MethodGet, "/v1/models/m/route", nil, http.StatusOK)
	if gotBranch != "" {
		t.Fatalf("omitted session_id passed branch %q, want empty", gotBranch)
	}
	if strings.Contains(raw, `"sticky"`) || strings.Contains(raw, `"sticky_expires_in_ms"`) {
		t.Fatalf("non-sticky route must omit sticky fields: %s", raw)
	}
}

// Old route_preview.go ThinkingLevels: the user's ladder when set, else
// the family's when a channel would serve the model, else none; an unknown
// model has none, and so does a model that does not output text, though
// its key reads as a family's. Always {levels: [...]}, never null.
func TestModelThinking(t *testing.T) {
	a := newAPI(t)
	for _, key := range []string{"gpt-6-luna", "glm-5", "gemini-nano-banana-2.1",
		"minimax-h3-image", "qwen-image-3.0-pro", "doubao-seedream-5-5"} {
		a.s.models[key] = newModel(t, key, nil)
	}
	// A pure-image model stored with a ladder of its own, and one its user
	// declares image-only under a key that reads as a text family's.
	a.s.models["glm-image"] = newModel(t, "glm-image", []kernel.ThinkingLevel{"off", "high"})
	pic := newModel(t, "glm-pic-mine", nil)
	if err := pic.SetCapabilities(domain.Capabilities{Limits: domain.Limits{ContextWindow: 10, MaxOutput: 1},
		Modalities: domain.Modalities{Out: []domain.Modality{domain.ModalityImage}}}); err != nil {
		t.Fatal(err)
	}
	a.s.models["glm-pic-mine"] = pic
	a.s.models["mine"] = newModel(t, "mine", []kernel.ThinkingLevel{"off", "fast", "deep"})
	a.s.models["gpt-6-luna-custom"] = newModel(t, "gpt-6-luna-custom", []kernel.ThinkingLevel{"low", "max"})
	a.s.models["glm-5-custom"] = newModel(t, "glm-5-custom", []kernel.ThinkingLevel{"off", "high"})
	for _, c := range []struct {
		key     string
		formats []domain.Format
		want    string
	}{
		{"mine", nil, `{"levels":["off","fast","deep"]}`},
		{"gpt-6-luna", []domain.Format{domain.FormatOpenAI, domain.FormatOpenRouter}, `{"levels":["off","low","medium","high","xhigh"]}`},
		{"gpt-6-luna", []domain.Format{domain.FormatOpenRouter, domain.FormatOpenAI}, `{"levels":["off","low","medium","high","xhigh","max"]}`},
		{"gpt-6-luna", []domain.Format{domain.FormatNewAPI}, `{"levels":["off","low","medium","high","xhigh"]}`},
		{"gpt-6-luna", nil, `{"levels":[]}`},
		{"gpt-6-luna-custom", []domain.Format{domain.FormatOpenAI}, `{"levels":["low","max"]}`},
		{"glm-5", []domain.Format{domain.FormatOpenAI}, `{"levels":["low","high","max"]}`},
		{"glm-5-custom", []domain.Format{domain.FormatOpenAI}, `{"levels":["off","high"]}`},
		{"gemini-nano-banana-2.1", []domain.Format{domain.FormatOpenAI}, `{"levels":["low","medium","high"]}`},
		{"glm-image", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"glm-image", []domain.Format{domain.FormatOpenRouter}, `{"levels":[]}`},
		{"glm-pic-mine", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"minimax-h3-image", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"qwen-image-3.0-pro", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"doubao-seedream-5-5", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"plain", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
		{"nope", []domain.Format{domain.FormatOpenAI}, `{"levels":[]}`},
	} {
		a.d.router = previewRouter{formats: c.formats}
		if got := a.expect(t, http.MethodGet, "/v1/models/"+c.key+"/thinking", nil, http.StatusOK); got != c.want {
			t.Errorf("%s with %v = %s, want %s", c.key, c.formats, got, c.want)
		}
	}
}

func newModel(t *testing.T, key string, ladder []kernel.ThinkingLevel) *domain.CatalogModel {
	t.Helper()
	caps := domain.Capabilities{Limits: domain.Limits{ContextWindow: 10, MaxOutput: 1}, Thinking: domain.ThinkingSupport{Levels: ladder}}
	m, err := domain.NewCatalogModel(domain.ModelID("mdl_"+key), domain.OwnerScope("alice"), key, caps)
	if err == nil {
		err = m.SetClientKey(key)
	}
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// When a concurrent provider update narrows the channel's supported formats
// while a binding write loses its CAS and retries under lastWins, the retry
// re-validates against the narrowed channel formats and answers 422 instead of
// writing the revoked format back.
func TestBindingRetryRejectsConcurrentFormatNarrowing(t *testing.T) {
	t.Run("update linked binding", func(t *testing.T) {
		a := newAPI(t)
		a.expect(t, http.MethodPost, "/v1/providers/p/bindings",
			map[string]any{"model_id": "m", "supported_formats": []string{"openai"}}, http.StatusCreated)
		a.s.conflicts = 1
		a.s.onConflict = func() {
			if err := a.s.ch.SetFormats([]domain.Format{domain.FormatOpenAI}); err != nil {
				t.Fatal(err)
			}
			a.s.ch.MarkSaved()
		}
		raw := a.expect(t, http.MethodPut, "/v1/providers/p/bindings/m",
			map[string]any{"supported_formats": []string{"anthropic"}}, http.StatusUnprocessableEntity)
		if !strings.Contains(raw, `"error":"invalid_formats"`) {
			t.Fatalf("body = %s", raw)
		}
		if got := a.bindings(t); got != `[{"model_id":"m","supported_formats":["openai"]}]` {
			t.Fatalf("bindings = %s", got)
		}
	})

	t.Run("add linked binding", func(t *testing.T) {
		a := newAPI(t)
		a.s.conflicts = 1
		a.s.onConflict = func() {
			if err := a.s.ch.SetFormats([]domain.Format{domain.FormatOpenAI}); err != nil {
				t.Fatal(err)
			}
			a.s.ch.MarkSaved()
		}
		raw := a.expect(t, http.MethodPost, "/v1/providers/p/bindings",
			map[string]any{"model_id": "m", "supported_formats": []string{"anthropic"}}, http.StatusUnprocessableEntity)
		if !strings.Contains(raw, `"error":"invalid_formats"`) {
			t.Fatalf("body = %s", raw)
		}
		if got := a.bindings(t); got != `[]` {
			t.Fatalf("bindings = %s", got)
		}
	})

	t.Run("update unlinked binding", func(t *testing.T) {
		a := newAPI(t)
		a.expect(t, http.MethodPost, "/v1/providers/p/bindings",
			map[string]any{"model_id": "", "override_api_id": "vendor/x", "supported_formats": []string{"openai"}}, http.StatusCreated)
		a.s.conflicts = 1
		a.s.onConflict = func() {
			if err := a.s.ch.SetFormats([]domain.Format{domain.FormatOpenAI}); err != nil {
				t.Fatal(err)
			}
			a.s.ch.MarkSaved()
		}
		raw := a.expect(t, http.MethodPut, unlinkedPath,
			map[string]any{"supported_formats": []string{"anthropic"}}, http.StatusUnprocessableEntity)
		if !strings.Contains(raw, `"error":"invalid_formats"`) {
			t.Fatalf("body = %s", raw)
		}
		if got := a.bindings(t); got != `[{"model_id":"","override_api_id":"vendor/x","supported_formats":["openai"]}]` {
			t.Fatalf("bindings = %s", got)
		}
	})
}
