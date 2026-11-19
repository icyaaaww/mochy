package models

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// endpoints is the provider's "endpoints" as listed.
func (a *api) endpoints(t *testing.T) string {
	t.Helper()
	var list []struct {
		Endpoints json.RawMessage `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(a.expect(t, http.MethodGet, "/v1/providers", nil, http.StatusOK)), &list); err != nil || len(list) != 1 {
		t.Fatalf("providers: %v", err)
	}
	return string(list[0].Endpoints)
}

// Old TestProviderEndpointsAlwaysListed, TestProviderEndpointsRoundTrip and
// TestProviderEndpointsRejected at the HTTP layer: {} when none; PUT
// without or with null keeps, a map replaces, {} clears; refused endpoints
// are 422 invalid_endpoints with the reason and change nothing; the
// response carries them as stored.
func TestProviderEndpoints(t *testing.T) {
	a := newAPI(t)
	if got := a.endpoints(t); got != `{}` {
		t.Fatalf("none = %s, want {}", got)
	}
	const stored = `{"anthropic":{"mode":"base","url":"https://relay.test/claude"}}`
	for _, step := range []struct {
		name string
		body string
		code int
		want string
	}{
		{"replace", `{"endpoints":{"anthropic":{"mode":"base","url":"https://relay.test/claude"}}}`, http.StatusOK, stored},
		{"absent keeps", `{"name":"p"}`, http.StatusOK, stored},
		{"null keeps", `{"endpoints":null}`, http.StatusOK, stored},
		{"refused", `{"endpoints":{"openai":{"mode":"path","url":"https://relay.test"}}}`, http.StatusUnprocessableEntity, stored},
		{"not the channel's", `{"endpoints":{"google":{"mode":"base","url":"https://relay.test"}}}`, http.StatusUnprocessableEntity, stored},
		{"clear", `{"endpoints":{}}`, http.StatusOK, `{}`},
	} {
		code, raw := a.doRaw(t, http.MethodPut, "/v1/providers/p", step.body)
		if code != step.code {
			t.Fatalf("%s: %d %s, want %d", step.name, code, raw, step.code)
		}
		if code == http.StatusUnprocessableEntity && (!strings.Contains(raw, `"error":"invalid_endpoints"`) || !strings.Contains(raw, `"detail":"`)) {
			t.Fatalf("%s: body %s", step.name, raw)
		}
		if code == http.StatusOK && !strings.Contains(raw, `"endpoints":`+step.want) {
			t.Fatalf("%s: response %s lacks endpoints %s", step.name, raw, step.want)
		}
		if got := a.endpoints(t); got != step.want {
			t.Fatalf("%s: endpoints %s, want %s", step.name, got, step.want)
		}
	}
}

func (a *api) doRaw(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	return a.do(t, method, path, v)
}
