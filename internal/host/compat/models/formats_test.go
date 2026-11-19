package models

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/model/domain"
)

// Old provider_handler.go stores supported_formats unchecked and
// provider.go factoryOf sends a name it does not know as Chat Completions:
// a format the server cannot hold is stored as openai, a repeat once; an empty
// list is the channel's default, openai.
func TestProviderFormats(t *testing.T) {
	for _, c := range []struct {
		in   []string
		want []domain.Format
	}{
		{nil, nil},
		{[]string{"openai-response"}, []domain.Format{domain.FormatOpenAIResponses}},
		{[]string{"anthropic", "anthropic"}, []domain.Format{domain.FormatAnthropic}},
		{[]string{"brand-new", "anthropic"}, []domain.Format{domain.FormatOpenAI, domain.FormatAnthropic}},
		{[]string{"openai", "brand-new"}, []domain.Format{domain.FormatOpenAI}},
		{[]string{}, []domain.Format{domain.FormatOpenAI}},
	} {
		if got := providerFormats(c.in); !slices.Equal(got, c.want) {
			t.Errorf("providerFormats(%q) = %v, want %v", c.in, got, c.want)
		}
	}
	// openai-response alone is no callable format; the channel calls
	// through openai until a Responses client exists.
	if got := primary([]domain.Format{domain.FormatOpenAIResponses}); got != domain.FormatOpenAI {
		t.Errorf("primary of openai-response alone = %s", got)
	}
}

// Old provider_handler.go:246-258: [] clears the formats, and endpoints
// with them; absent keeps both. The server keeps at least one format, so [] is the
// default openai; an unknown or repeated name is not refused.
func TestUpdateProviderFormats(t *testing.T) {
	a := newAPI(t)
	a.doRaw(t, http.MethodPut, "/v1/providers/p", `{"endpoints":{"anthropic":{"mode":"base","url":"https://relay.test/claude"}}}`)
	for _, step := range []struct {
		name, body string
		formats    string
		endpoints  string
	}{
		{"absent keeps", `{"name":"p"}`, `["openai","anthropic"]`, `{"anthropic":`},
		{"repeat and unknown", `{"supported_formats":["anthropic","anthropic","brand-new"]}`, `["anthropic","openai"]`, `{"anthropic":`},
		{"empty clears", `{"supported_formats":[]}`, `["openai"]`, `{}`},
		{"openai-response", `{"supported_formats":["openai-response"]}`, `["openai-response"]`, `{}`},
	} {
		code, raw := a.doRaw(t, http.MethodPut, "/v1/providers/p", step.body)
		if code != http.StatusOK || !strings.Contains(raw, `"supported_formats":`+step.formats) ||
			!strings.Contains(raw, `"endpoints":`+step.endpoints) {
			t.Fatalf("%s: %d %s", step.name, code, raw)
		}
	}
}
