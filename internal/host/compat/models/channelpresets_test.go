package models

import (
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

// fakeProbe answers every read with result or balance/err, and keeps the
// last target it was asked to read.
type fakeProbe struct {
	owner   kernel.OwnerID
	got     modelapp.ProbeTarget
	asked   int
	result  domain.ProbeResult
	balance *domain.ChannelBalance
	err     error
}

func (f *fakeProbe) Probe(_ context.Context, o kernel.OwnerID, t modelapp.ProbeTarget) (domain.ProbeResult, error) {
	f.owner, f.got, f.asked = o, t, f.asked+1
	return f.result, f.err
}

func (f *fakeProbe) Balance(_ context.Context, o kernel.OwnerID, t modelapp.ProbeTarget) (*domain.ChannelBalance, error) {
	f.owner, f.got, f.asked = o, t, f.asked+1
	return f.balance, f.err
}

// twoChannels are alice's "ahm" (AiHubMix's address) and "p" (an address
// no known channel has); the deployment's "managed:off" is none of hers.
type twoChannels struct {
	channels
	views map[string]modelapp.ChannelView
}

func (c twoChannels) List(context.Context, domain.Scope) ([]modelapp.ChannelView, error) {
	return []modelapp.ChannelView{c.views["ahm"], c.views["p"]}, nil
}

type twoSettings struct {
	settings
	c twoChannels
}

func (s twoSettings) ChannelByKey(_ context.Context, _ kernel.OwnerID, key string) (modelapp.ChannelView, error) {
	v, ok := s.c.views[key]
	if !ok {
		return modelapp.ChannelView{}, modelapp.ErrNotFound
	}
	return v, nil
}

func (s twoSettings) ChannelOrder(context.Context, kernel.OwnerID) ([]string, error) {
	return []string{"ahm", "p", "managed:off"}, nil
}

type noCatalog struct{ catalog }

func (noCatalog) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	return nil, nil
}

// probeAPI serves the provider routes with reads through probe.
func probeAPI(t *testing.T, probe *fakeProbe) http.Handler {
	t.Helper()
	view := func(id, key, base string) modelapp.ChannelView {
		return modelapp.ChannelView{ID: domain.ChannelID(id), Key: key, Scope: domain.OwnerScope("alice"), Name: key,
			BaseURL: base, Format: domain.FormatOpenAI, Formats: []domain.Format{domain.FormatOpenAI},
			State: domain.StateEnabled, Location: domain.Location{Kind: egressdomain.LocationServer}, Endpoints: domain.Endpoints{}}
	}
	c := twoChannels{views: map[string]modelapp.ChannelView{
		"ahm": view("ch_ahm", "ahm", "https://aihubmix.com/v1"),
		"p":   view("ch_p", "p", "https://example.test/v1"),
	}}
	d := &deps{catalog: noCatalog{}, channels: c, settings: twoSettings{c: c},
		officialModel: set(nil), log: slog.New(slog.DiscardHandler)}
	if probe != nil {
		d.probe = probe
	}
	mux := http.NewServeMux()
	d.register(mux)
	return mux
}

func call(t *testing.T, h http.Handler, method, path string, body any) (int, string) {
	t.Helper()
	var r *http.Request
	switch b := body.(type) {
	case nil:
		r = httptest.NewRequest(method, path, nil)
	case string:
		r = httptest.NewRequest(method, path, strings.NewReader(b))
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		r = httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	}
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "alice"}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec.Code, rec.Body.String()
}

// Port of TestListPresets (main #161): the known channels as the client
// gets them, no headers, no verified_at, endpoints always an object, old
// format names; served whether or not channels can be read.
func TestListChannelPresets(t *testing.T) {
	for _, h := range []http.Handler{probeAPI(t, &fakeProbe{}), probeAPI(t, nil)} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/providers/presets", nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "private, max-age=3600" {
			t.Fatalf("%d cache %q", rec.Code, rec.Header().Get("Cache-Control"))
		}
		body := rec.Body.String()
		if strings.Contains(body, "headers") || strings.Contains(body, "verified_at") || strings.Contains(body, "Mochy") {
			t.Fatalf("internal fields sent: %s", body)
		}
		var presets []map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &presets); err != nil || len(presets) != 12 {
			t.Fatalf("%v: %d presets", err, len(presets))
		}
		for _, p := range presets {
			if e := string(p["endpoints"]); e == "" || e == "null" {
				t.Errorf("%s endpoints %q", p["id"], e)
			}
			for _, f := range []string{"id", "name", "group", "match", "base_url", "formats", "model_list", "links"} {
				if _, ok := p[f]; !ok {
					t.Errorf("%s lacks %s", p["id"], f)
				}
			}
		}
		if string(presets[1]["check"]) != `"/dashboard/billing/subscription"` || string(presets[4]["currency"]) != `"CNY"` {
			t.Fatalf("check %s currency %s", presets[1]["check"], presets[4]["currency"])
		}
		if string(presets[1]["endpoints"]) != `{"anthropic":{"mode":"base","url":"https://aihubmix.com"},"google":{"mode":"base","url":"https://aihubmix.com/gemini"}}` {
			t.Fatalf("aihubmix endpoints %s", presets[1]["endpoints"])
		}
		if string(presets[1]["formats"]) != `["openai","openai-response","anthropic","google"]` {
			t.Fatalf("aihubmix formats %s", presets[1]["formats"])
		}
	}
}

// Port of TestProviderPresetID: a channel at a known address is listed
// with its preset_id; one at any other address without one.
func TestProviderPresetID(t *testing.T) {
	code, body := call(t, probeAPI(t, nil), http.MethodGet, "/v1/providers", nil)
	var list []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &list); code != http.StatusOK || err != nil || len(list) != 2 {
		t.Fatalf("%d %s", code, body)
	}
	if got := string(list[0]["preset_id"]); got != `"aihubmix"` {
		t.Fatalf("ahm preset_id %s", got)
	}
	if _, ok := list[1]["preset_id"]; ok {
		t.Fatal("unknown address got a preset_id")
	}
}

// Port of TestProbeRoute: a saved channel is read with its stored key, or
// a key given; a draft as sent. The result goes back in the old shape.
func TestProbeRoute(t *testing.T) {
	probe := &fakeProbe{result: domain.ProbeResult{Auth: domain.AuthOK, Models: []domain.ChannelModel{{ID: "m", ContextWindow: 128000}}}}
	h := probeAPI(t, probe)
	code, body := call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "ahm"})
	if code != http.StatusOK || body != `{"auth":"ok","models":[{"id":"m","context_window":128000}]}`+"\n" {
		t.Fatalf("saved: %d %s", code, body)
	}
	if probe.owner != "alice" || probe.got.Channel != "ch_ahm" || probe.got.Scope != domain.OwnerScope("alice") ||
		probe.got.Key.Reveal() != "" || probe.got.Draft != nil {
		t.Fatalf("saved read as %+v", probe.got)
	}
	if code, _ := call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "ahm", "api_key": " sk-new "}); code != 200 || probe.got.Key.Reveal() != "sk-new" {
		t.Fatalf("saved, new key: %d %q", code, probe.got.Key.Reveal())
	}
	draft := map[string]any{
		"base_url": "https://aihubmix.com/v1", "formats": []string{"openai", "openai-response", "anthropic"}, "api_key": "sk-draft",
		"endpoints": map[string]any{"anthropic": map[string]string{"mode": "base", "url": "https://aihubmix.com"}},
	}
	if code, body := call(t, h, http.MethodPost, "/v1/providers/probe", draft); code != 200 {
		t.Fatalf("draft: %d %s", code, body)
	}
	d := probe.got.Draft
	if d == nil || d.BaseURL != "https://aihubmix.com/v1" || d.Location.Kind != egressdomain.LocationServer ||
		d.Endpoints[domain.FormatAnthropic].URL != "https://aihubmix.com" || d.Key.Reveal() != "sk-draft" ||
		len(d.Formats) != 3 || d.Formats[1] != domain.FormatOpenAIResponses {
		t.Fatalf("draft read as %+v", d)
	}
	for _, missing := range []string{"gone", "managed:off"} {
		if code, _ := call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": missing}); code != http.StatusNotFound {
			t.Fatalf("%s: %d", missing, code)
		}
	}
	refused := &domain.ProbeError{Kind: domain.ProbeAuth, Status: 401}
	probe.result = domain.ProbeResult{Auth: domain.AuthInvalid, Error: refused, Models: []domain.ChannelModel{}, ModelsError: refused}
	_, body = call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "ahm"})
	if body != `{"auth":"invalid","error":{"kind":"auth","status":401},"models":[],"models_error":{"kind":"auth","status":401}}`+"\n" {
		t.Fatalf("refused: %s", body)
	}
	probe.result = domain.ProbeResult{Auth: domain.AuthOK, Models: []domain.ChannelModel{},
		Balance: &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "79.37", Currency: "CNY"}}
	if _, body = call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "ahm"}); body !=
		`{"auth":"ok","models":[],"balance":{"kind":"account","amount":"79.37","currency":"CNY"}}`+"\n" {
		t.Fatalf("balance: %s", body)
	}
}

// Port of TestProbeDraftRejected: a draft is checked as creating it would
// be. The machine case answers what creating a channel on a machine that is
// not the caller's answers in mochy (404 MACHINE_NOT_FOUND).
func TestProbeDraftRejected(t *testing.T) {
	probe := &fakeProbe{}
	h := probeAPI(t, probe)
	for _, tt := range []struct {
		name string
		body any
		err  error
		code int
	}{
		{"no address", map[string]any{"formats": []string{"openai"}}, nil, http.StatusBadRequest},
		{"bad scheme", map[string]any{"base_url": "file:///etc/passwd"}, nil, http.StatusBadRequest},
		{"metadata address", map[string]any{"base_url": "http://169.254.169.254/v1"}, nil, http.StatusBadRequest},
		{"endpoint of another format", map[string]any{"base_url": "https://a.test/v1", "formats": []string{"openai"},
			"endpoints": map[string]any{"anthropic": map[string]string{"mode": "base", "url": "https://a.test"}}},
			domain.ErrInvalidEndpoints, http.StatusUnprocessableEntity},
		{"unknown mode", map[string]any{"base_url": "https://a.test/v1", "execution_mode": "carrier-pigeon"}, nil, http.StatusBadRequest},
		{"client mode", map[string]any{"base_url": "https://a.test/v1", "execution_mode": "client"}, nil, http.StatusUnprocessableEntity},
		{"machine without id", map[string]any{"base_url": "https://a.test/v1", "execution_mode": "machine"}, nil, http.StatusBadRequest},
		{"machine not the caller's", map[string]any{"base_url": "https://a.test/v1", "execution_mode": "machine", "machine_id": "m"},
			modelapp.ErrNotFound, http.StatusNotFound},
		{"not json", "{", nil, http.StatusBadRequest},
		{"too large", `{"base_url":"https://a.test/v1","api_key":"` + strings.Repeat("k", 64<<10) + `"}`, nil, http.StatusBadRequest},
	} {
		probe.err, probe.asked = tt.err, 0
		code, body := call(t, h, http.MethodPost, "/v1/providers/probe", tt.body)
		if code != tt.code {
			t.Errorf("%s: %d %s, want %d", tt.name, code, body, tt.code)
		}
		if tt.err == nil && probe.asked != 0 {
			t.Errorf("%s: the probe was asked", tt.name)
		}
	}
	if _, body := call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{}); !strings.Contains(body, "provider_id or base_url is required") {
		t.Fatalf("empty: %s", body)
	}
}

// Port of TestBalanceRoute: the balance, none to read, or why the read
// failed.
func TestBalanceRoute(t *testing.T) {
	probe := &fakeProbe{balance: &domain.ChannelBalance{Kind: domain.BalanceAccount, Amount: "79.37", Currency: "CNY"}}
	h := probeAPI(t, probe)
	if code, body := call(t, h, http.MethodGet, "/v1/providers/ahm/balance", nil); code != 200 || body != `{"kind":"account","amount":"79.37","currency":"CNY"}`+"\n" {
		t.Fatalf("balance: %d %s", code, body)
	}
	if probe.got.Channel != "ch_ahm" || probe.got.Key.Reveal() != "" {
		t.Fatalf("read as %+v", probe.got)
	}
	for _, missing := range []string{"gone", "managed:off"} {
		if code, body := call(t, h, http.MethodGet, "/v1/providers/"+missing+"/balance", nil); code != http.StatusNotFound || !strings.Contains(body, "provider not found") {
			t.Fatalf("%s: %d %s", missing, code, body)
		}
	}
	probe.balance, probe.err = nil, domain.ErrNoBalance
	if code, body := call(t, h, http.MethodGet, "/v1/providers/ahm/balance", nil); code != http.StatusNotFound || !strings.Contains(body, "channel reports no balance") {
		t.Fatalf("no balance: %d %s", code, body)
	}
	probe.err = &domain.ProbeError{Kind: domain.ProbeAuth, Status: 401}
	code, body := call(t, h, http.MethodGet, "/v1/providers/ahm/balance", nil)
	if code != http.StatusBadGateway || body != `{"error":"upstream balance unavailable","kind":"auth","status":401}`+"\n" {
		t.Fatalf("failed read: %d %s", code, body)
	}
	probe.err = modelapp.ErrConflict
	if code, body := call(t, h, http.MethodGet, "/v1/providers/ahm/balance", nil); code != http.StatusInternalServerError || !strings.Contains(body, "channel read failed") {
		t.Fatalf("other failure: %d %s", code, body)
	}
}

// Without channel reads the probe and balance routes are not mounted.
func TestProbeRoutesNeedProbe(t *testing.T) {
	h := probeAPI(t, nil)
	if code, _ := call(t, h, http.MethodPost, "/v1/providers/probe", map[string]any{"provider_id": "ahm"}); code == http.StatusOK {
		t.Fatal("probe served without reads")
	}
}
