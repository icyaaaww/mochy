package probe

import (
	"reflect"
	"testing"

	"github.com/mochyai/mochy/internal/model/domain"
)

// Anthropic's list, in its documented shape (no key was at hand).
const anthropicList = `{"data":[{"type":"model","id":"claude-opus-5-5","display_name":"Claude Opus 5.5","created_at":"2026-09-01T00:00:00Z","max_input_tokens":1000000},
{"type":"model","id":"claude-haiku-5-5","display_name":"Claude Haiku 5.5","created_at":"2026-09-01T00:00:00Z"}],"has_more":false}`

// Anthropic: x-api-key and its version header, limit 1000; the real 401
// for a bad key; the real 403 refusing the server's region.
func TestProbeAnthropic(t *testing.T) {
	for _, tt := range []struct {
		name   string
		rep    reply
		auth   domain.ProbeAuthResult
		err    *domain.ProbeError
		models string
	}{
		{"ok", reply{200, anthropicList}, domain.AuthOK, nil, "claude-haiku-5-5,claude-opus-5-5"},
		{"bad key", reply{401, fixture(t, "ant_bad.json")}, domain.AuthInvalid, &domain.ProbeError{Kind: domain.ProbeAuth, Status: 401}, ""},
		{"region", reply{403, fixture(t, "ant_region.json")}, domain.AuthUnknown, &domain.ProbeError{Kind: domain.ProbeRegion, Status: 403}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u := newUpstream(t, map[string]reply{"/v1/v1/models?limit=1000": tt.rep})
			got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "anthropic", "sk-ant-test"))
			if got.Auth != tt.auth || !reflect.DeepEqual(got.Error, tt.err) || ids(got.Models) != tt.models {
				t.Fatalf("auth %s error %+v models %s", got.Auth, got.Error, ids(got.Models))
			}
			h, ok := u.got("/v1/v1/models?limit=1000")
			if !ok || h.Get("X-Api-Key") != "sk-ant-test" || h.Get("Anthropic-Version") != "2023-06-01" || h.Get("Authorization") != "" {
				t.Fatalf("request headers %v", h)
			}
			if tt.name == "ok" && (got.Models[1].Name != "Claude Opus 5.5" || got.Models[1].ContextWindow != 1000000) {
				t.Fatalf("model %+v", got.Models[1])
			}
		})
	}
}

// Gemini's native list, in its documented shape: followed page by page,
// only the models that generate content, without "models/".
func TestProbeGemini(t *testing.T) {
	u := newUpstream(t, map[string]reply{
		"/v1/v1beta/models?pageSize=1000": {200, `{"models":[{"name":"models/gemini-4-argon","displayName":"Gemini 4 Argon","inputTokenLimit":1048576,"outputTokenLimit":65536,"supportedGenerationMethods":["generateContent","countTokens"]},
{"name":"models/gemini-embedding-002","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"p2"}`},
		"/v1/v1beta/models?pageSize=1000&pageToken=p2": {200, `{"models":[{"name":"models/gemini-3.8-flash","displayName":"Gemini 3.8 Flash","inputTokenLimit":1048576,"supportedGenerationMethods":["generateContent"]}]}`},
	})
	got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "google", "AIza-test"))
	if got.Auth != domain.AuthOK || ids(got.Models) != "gemini-3.8-flash,gemini-4-argon" {
		t.Fatalf("auth %s models %s", got.Auth, ids(got.Models))
	}
	if m := got.Models[1]; m.Name != "Gemini 4 Argon" || m.ContextWindow != 1048576 || m.MaxOutput != 65536 {
		t.Fatalf("model %+v", m)
	}
	if h, _ := u.got("/v1/v1beta/models?pageSize=1000"); h.Get("X-Goog-Api-Key") != "AIza-test" {
		t.Fatal("list sent without the key")
	}
}

// Gemini refuses a bad key with 400 API_KEY_INVALID (recorded).
func TestProbeGeminiBadKey(t *testing.T) {
	u := newUpstream(t, map[string]reply{"/v1/v1beta/models?pageSize=1000": {400, fixture(t, "gem_bad.json")}})
	got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "google", "AIza-bad"))
	if got.Auth != domain.AuthInvalid || got.Error == nil || got.Error.Kind != domain.ProbeAuth || got.Error.Status != 400 {
		t.Fatalf("auth %s error %+v", got.Auth, got.Error)
	}
}

// 智谱 lists nothing a key can read: no request, nothing known.
func TestProbeNone(t *testing.T) {
	u := newUpstream(t, nil)
	got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "zhipuai", "k.secret"))
	want := domain.ProbeResult{Auth: domain.AuthUnknown, Models: []domain.ChannelModel{}}
	if !reflect.DeepEqual(got, want) || u.count() != 0 {
		t.Fatalf("got %+v after %d requests", got, u.count())
	}
}

// A channel not known is read by its first format; one that lists
// OpenAI's way and needs no key (a local server) still lists.
func TestProbeUnknownChannel(t *testing.T) {
	u := newUpstream(t, map[string]reply{
		"/v1/models":               {200, `[{"id":"local-b"},{"id":"local-a","context_length":"32768"}]`},
		"/v1/v1/models?limit=1000": {200, anthropicList},
	})
	c := channel(t, u, "", "")
	got := newReader(&sender{}).Probe(t.Context(), c)
	if got.Auth != domain.AuthUnknown || ids(got.Models) != "local-a,local-b" || got.Models[0].ContextWindow != 32768 {
		t.Fatalf("openai-first: auth %s models %+v", got.Auth, got.Models)
	}
	c = withFormats(t, c, domain.FormatAnthropic, domain.FormatOpenAI)
	if got := newReader(&sender{}).Probe(t.Context(), c); ids(got.Models) != "claude-haiku-5-5,claude-opus-5-5" {
		t.Fatalf("anthropic-first: models %s", ids(got.Models))
	}
}

// A list the channel's reader cannot parse is read OpenAI's way; one
// neither can read is an error, not an empty list that looks fine.
func TestProbeListFallback(t *testing.T) {
	u := newUpstream(t, map[string]reply{"/v1/v1/models?limit=1000": {200, `[{"id":"relay-model"}]`}})
	got := newReader(&sender{}).Probe(t.Context(), channel(t, u, "anthropic", "k"))
	if ids(got.Models) != "relay-model" || got.ModelsError != nil {
		t.Fatalf("fallback: models %s error %+v", ids(got.Models), got.ModelsError)
	}
	u = newUpstream(t, map[string]reply{"/v1/models": {200, `<html>maintenance</html>`}})
	got = newReader(&sender{}).Probe(t.Context(), channel(t, u, "deepseek", ""))
	if got.ModelsError == nil || got.ModelsError.Kind != domain.ProbeHTTP || len(got.Models) != 0 {
		t.Fatalf("unreadable: models %s error %+v", ids(got.Models), got.ModelsError)
	}
}
