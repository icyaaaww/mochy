package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/app/apptest"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// memRepo keeps settings and keys per owner in memory.
type memRepo struct {
	mu   sync.Mutex
	sets map[kernel.OwnerID]domain.WebSettings
	keys map[kernel.OwnerID]map[string]kernel.Secret
}

func (r *memRepo) Choice(_ context.Context, o kernel.OwnerID) (domain.WebSettings, map[string]app.StoredKey, error) {
	set, _, err := r.View(context.Background(), o)
	r.mu.Lock()
	defer r.mu.Unlock()
	keys := map[string]app.StoredKey{}
	for _, p := range []string{set.Provider, set.FetchProvider} {
		if k, ok := r.keys[o][p]; ok {
			keys[p] = app.StoredKey{Secret: k}
		}
	}
	return set, keys, err
}

func (r *memRepo) View(_ context.Context, o kernel.OwnerID) (domain.WebSettings, []string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	set, ok := r.sets[o]
	if !ok {
		set = domain.DefaultWeb
	}
	saved := []string{}
	for _, p := range domain.KeyProviders {
		if _, ok := r.keys[o][p]; ok {
			saved = append(saved, p)
		}
	}
	return set, saved, nil
}

func (r *memRepo) Update(_ context.Context, o kernel.OwnerID, u app.WebUpdate) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sets == nil {
		r.sets, r.keys = map[kernel.OwnerID]domain.WebSettings{}, map[kernel.OwnerID]map[string]kernel.Secret{}
	}
	r.sets[o] = u.Settings
	if r.keys[o] == nil {
		r.keys[o] = map[string]kernel.Secret{}
	}
	for p, k := range u.Keys {
		if k.Reveal() == "" {
			delete(r.keys[o], p)
		} else {
			r.keys[o][p] = k
		}
	}
	return nil
}

func newWeb(t *testing.T, r app.WebRepo) *app.Web {
	t.Helper()
	w, err := app.NewWeb(app.WebDeps{Repo: r, Model: apptest.NoModelSearch{}, Hosted: apptest.Hosted(nil, nil),
		Default: app.Deployment{SearchName: "firecrawl", FetchName: "jina"}})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func call(t *testing.T, h http.Handler, method, owner, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/tools/web-settings", strings.NewReader(body))
	if owner != "" {
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: kernel.OwnerID(owner), Subject: owner}))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

type settingsJSON struct {
	Method          string          `json:"method"`
	Model           string          `json:"model"`
	Provider        string          `json:"provider"`
	FetchMethod     string          `json:"fetch_method"`
	FetchProvider   string          `json:"fetch_provider"`
	Keys            map[string]bool `json:"keys"`
	Deployment      string          `json:"deployment"`
	DeploymentFetch string          `json:"deployment_fetch"`
	Providers       []string        `json:"providers"`
	FetchProviders  []string        `json:"fetch_providers"`
}

func decodeSettings(t *testing.T, rec *httptest.ResponseRecorder) settingsJSON {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var s settingsJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// A user who never chose is on auto for both with no key saved, and sees
// the deployment's default providers by name and the providers to choose
// from for each.
func TestWebSettingsDefault(t *testing.T) {
	h := handler(catalog(t), newWeb(t, &memRepo{}))
	got := decodeSettings(t, call(t, h, http.MethodGet, "o1", ""))
	want := settingsJSON{Method: "auto", FetchMethod: "auto",
		Keys:       map[string]bool{"brave": false, "deepseek": false, "exa": false, "firecrawl": false, "jina": false, "tavily": false},
		Deployment: "firecrawl", DeploymentFetch: "jina", Providers: []string{"brave", "deepseek", "exa", "firecrawl", "tavily"},
		FetchProviders: []string{"deepseek", "exa", "firecrawl", "jina", "tavily"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// A key is write-only: saving it answers only that it is saved, and no
// response ever carries it; surrounding whitespace is trimmed; "" (or
// spaces only) clears it; other providers' keys stay.
func TestWebSettingsKeysWriteOnly(t *testing.T) {
	repo := &memRepo{}
	h := handler(catalog(t), newWeb(t, repo))
	rec := call(t, h, http.MethodPut, "o1", `{"method":"provider","provider":"exa","fetch_method":"provider","fetch_provider":"jina",`+
		`"keys":{"exa":"  sk-secret-1\n","brave":"bk-2","jina":"jk-3"}}`)
	if strings.Contains(rec.Body.String(), "sk-secret-1") || strings.Contains(rec.Body.String(), "bk-2") ||
		strings.Contains(rec.Body.String(), "jk-3") {
		t.Fatalf("a key was echoed: %s", rec.Body)
	}
	got := decodeSettings(t, rec)
	if got.Method != "provider" || got.Provider != "exa" || got.FetchMethod != "provider" || got.FetchProvider != "jina" ||
		!got.Keys["exa"] || !got.Keys["brave"] || !got.Keys["jina"] || got.Keys["tavily"] {
		t.Fatalf("after save: %+v", got)
	}
	if _, keys, _ := repo.Choice(t.Context(), "o1"); keys["exa"].Secret.Reveal() != "sk-secret-1" {
		t.Fatalf("exa key %q, want trimmed", keys["exa"].Secret.Reveal())
	}
	if get := call(t, h, http.MethodGet, "o1", ""); strings.Contains(get.Body.String(), "sk-secret-1") {
		t.Fatalf("GET echoed the key: %s", get.Body)
	}
	got = decodeSettings(t, call(t, h, http.MethodPut, "o1", `{"method":"auto","provider":"exa","fetch_method":"direct","keys":{"exa":"  "}}`))
	if got.Method != "auto" || got.Provider != "exa" || got.FetchMethod != "direct" || got.Keys["exa"] || !got.Keys["brave"] {
		t.Fatalf("after clear: %+v", got)
	}
	got = decodeSettings(t, call(t, h, http.MethodPut, "o1", `{"method":"model","model":"claude-x","fetch_method":"auto"}`))
	if got.Method != "model" || got.Model != "claude-x" || !got.Keys["brave"] {
		t.Fatalf("a PUT without keys changed them: %+v", got)
	}
}

// An unknown method or provider for search or fetch, a provider that does
// not do what it is chosen for, a provider method without a provider, a
// missing fetch method, a key for an unknown provider and a malformed body
// are 400 and change nothing.
func TestWebSettingsRejects(t *testing.T) {
	repo := &memRepo{}
	h := handler(catalog(t), newWeb(t, repo))
	for _, body := range []string{`{"method":"magic","fetch_method":"auto"}`, `{"method":"provider","provider":"bing","fetch_method":"auto"}`,
		`{"method":"provider","fetch_method":"auto"}`, `{"method":"auto","fetch_method":"magic"}`, `{"method":"auto"}`,
		`{"method":"auto","fetch_method":"provider"}`, `{"method":"auto","fetch_method":"provider","fetch_provider":"brave"}`,
		`{"method":"provider","provider":"jina","fetch_method":"auto"}`,
		`{"method":"auto","fetch_method":"auto","keys":{"bing":"k"}}`, `{"method":`, `{}`} {
		if rec := call(t, h, http.MethodPut, "o1", body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400: %s", body, rec.Code, rec.Body)
		}
	}
	if got := decodeSettings(t, call(t, h, http.MethodGet, "o1", "")); got.Method != "auto" || got.Provider != "" || got.FetchMethod != "auto" {
		t.Fatalf("rejected writes changed settings: %+v", got)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		if rec := call(t, h, method, "", `{"method":"auto","fetch_method":"auto"}`); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without principal: status %d", method, rec.Code)
		}
	}
	if rec := call(t, h, http.MethodPost, "o1", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", rec.Code)
	}
}
