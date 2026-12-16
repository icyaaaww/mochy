//go:build e2e

package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

// All bindings reach one scripted HTTP server. Its request bodies identify the
// selected upstream and give a single ordered trace across both routing layers.
func aggregateRouteConfig(t *testing.T, up *fakeoai.Server, grant int, sourcePolicy string) string {
	t.Helper()
	conf := fmt.Sprintf(`eino:
  default_model: published
  default_models: [{id: published, name: Published, context_window: 128000}]
  retry: {max_retries: 1, initial_delay: 0s, max_delay: 0s}
  channels:
    - id: public
      credits: {grant: %d}
      retry: %[3]s
      models: [{id: published, input_price: 1000000, output_price: 2000000, source_order: [a, b, c]}]
      sources:
        - {id: c, format: openai, base_url: %[2]q, api_key: example-c, models: [{id: published, api_model_id: private-c}]}
        - {id: b, format: openai, base_url: %[2]q, api_key: example-b, models: [{id: published, api_model_id: private-b}]}
        - {id: a, format: openai, base_url: %[2]q, api_key: example-a, models: [{id: published, api_model_id: private-a}]}
`, grant, up.URL(), sourcePolicy)
	path := filepath.Join(t.TempDir(), "deploy.yaml")
	if err := os.WriteFile(path, []byte(conf), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func checkSourceRequests(t *testing.T, up *fakeoai.Server, want []string) {
	t.Helper()
	var got []string
	for _, r := range up.ChatRequests() {
		var body struct{ Model string }
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		got = append(got, body.Model)
		if auth := r.Header.Get("Authorization"); auth != "Bearer example-"+strings.TrimPrefix(body.Model, "private-") {
			t.Errorf("model %s got the wrong credential", body.Model)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("upstream order %v, want %v", got, want)
	}
}

// Backbone check on the real server binary: --deploy-config routes published
// models sharing an api_model_id across distinct upstream protocols
// (Messages /v1/messages vs Chat Completions) and falls back on 503.
// Detailed routing-order, timeout, stop, and switch-during-backoff matrices
// live in internal/host/wiretest/aggregate_test.go.
func TestPublishedModelsChooseTheirOwnSourceProtocol(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	messages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var request struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		if r.URL.Path != "/v1/messages" || request.Model != "private-messages" || r.Header.Get("x-api-key") != "example-messages" {
			t.Errorf("wrong messages request: path %s model %s", r.URL.Path, request.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		if _, err := fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`); err != nil {
			t.Error(err)
		}
	}))
	defer messages.Close()
	chat := fakeoai.New(t, fakeoai.Text("first"), fakeoai.Text("second"))
	cfg := fmt.Sprintf(`eino:
  default_models: [{id: one, name: First, context_window: 128000}, {id: two, name: Second, context_window: 128000}]
  channels:
    - id: public
      retry: {max_retries: 0}
      models:
        - {id: one, api_model_id: shared, source_order: [chat, messages]}
        - {id: two, api_model_id: shared, source_order: [messages, chat]}
      sources:
        - {id: messages, format: anthropic, base_url: %q, api_key: example-messages, models: [{id: shared, api_model_id: private-messages}]}
        - {id: chat, format: openai, base_url: %q, api_key: example-chat, models: [{id: shared, api_model_id: private-chat}]}
`, messages.URL, chat.URL())
	path := filepath.Join(t.TempDir(), "deploy.yaml")
	if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	s := startServer(t, "server", sqliteEngine.dsn(t), t.TempDir(), "--deploy-config", path)
	var catalog []struct{ ID, Name string }
	s.call(http.MethodGet, "/api/models", nil, http.StatusOK, &catalog)
	for i, name := range []string{"First", "Second"} {
		at := slices.IndexFunc(catalog, func(m struct{ ID, Name string }) bool { return m.Name == name })
		if at < 0 {
			t.Fatalf("missing %s from catalog %v", name, catalog)
		}
		var agent struct{ ID string }
		s.call(http.MethodPost, "/api/agents", map[string]any{"id": strings.ToLower(name), "spec": map[string]any{"name": name, "mode": "chat", "model": catalog[at].ID}}, http.StatusCreated, &agent)
		adm := s.newTree(agent.ID, "hello")
		events := s.follow(adm, "").toEnd(t)
		s.checkCompleted(adm, events, strings.ToLower(name))
		if calls.Load() != int32(i) || len(modelNotices(t, events)) != 0 {
			t.Fatalf("model %s: answer %q, messages calls %d, events %s", name, text(events), calls.Load(), types(events))
		}
	}
	checkSourceRequests(t, chat, []string{"private-chat", "private-chat"})
}
