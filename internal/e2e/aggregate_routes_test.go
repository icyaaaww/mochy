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
	"time"

	"github.com/mochyai/mochy/internal/testkit/fakeoai"
)

const retrySourceOnce = "{max_retries: 1, initial_delay: 0s, max_delay: 0s, suspect_window: 0s}"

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

func configurePersonalRoute(s *proc, up *fakeoai.Server, order []string) {
	s.t.Helper()
	s.call(http.MethodPost, "/api/v1/providers", map[string]any{"id": "personal", "name": "personal", "api_key": "example-personal", "base_url": up.URL(), "supported_formats": []string{"openai"}}, http.StatusCreated, nil)
	s.call(http.MethodPost, "/api/v1/providers/personal/bindings", map[string]string{"model_id": "published", "override_api_id": "personal"}, http.StatusCreated, nil)
	s.call(http.MethodPost, "/api/v1/providers/reorder", map[string]any{"ids": order}, http.StatusNoContent, nil)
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

func TestAggregateRoutesThroughUserAndSourceOrder(t *testing.T) {
	t.Parallel()
	const a, b, c, p = "private-a", "private-b", "private-c", "personal"
	pass := []string{a, a, b, b, c, c}
	for _, tc := range []struct {
		name             string
		order            []string
		manual, failLast bool
		want             []string
		notices          []string
	}{
		{"primary succeeds", []string{"managed:public", p}, false, false, []string{a}, nil},
		{"same source recovers", []string{"managed:public", p}, false, false, []string{a, a}, nil},
		{"third source succeeds", []string{"managed:public", p}, false, false, []string{a, a, b, b, c}, nil},
		{"outer retry restarts sources", []string{"managed:public", p}, false, false, append(slices.Clone(pass), a), []string{"retry:public:1"}},
		{"exhausted public falls back to personal", []string{"managed:public", p}, false, false, append(slices.Repeat(pass, 2), p), []string{"retry:public:1", "fallback:public>personal:retries_exhausted"}},
		{"manual still switches sources", []string{"managed:public", p}, true, false, []string{a, a, b}, nil},
		{"manual stops at exhausted public", []string{"managed:public", p}, true, true, slices.Repeat(pass, 2), []string{"retry:public:1", "stopped:public:channel_failed"}},
		{"personal wins owner priority", []string{p, "managed:public"}, false, false, []string{p}, nil},
		{"personal fails into public", []string{p, "managed:public"}, false, false, []string{p, p, a}, []string{"retry:personal:1", "fallback:personal>public:retries_exhausted"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := fakeoai.Times(len(tc.want), fakeoai.Fail(http.StatusServiceUnavailable, "private-error"))
			for i, model := range tc.want {
				if model == p {
					replies[i] = fakeoai.Fail(503, "personal channel busy")
				}
			}
			if !tc.failLast {
				replies[len(replies)-1] = fakeoai.Text("ready")
			}
			up := fakeoai.New(t, replies...)
			s := startServer(t, "server", sqliteEngine.dsn(t), t.TempDir(), "--deploy-config", aggregateRouteConfig(t, up, 100, retrySourceOnce))
			configurePersonalRoute(s, up, tc.order)
			if tc.manual {
				s.call(http.MethodPut, "/api/v1/preferences", map[string]bool{"manual_channel_switch": true}, http.StatusOK, nil)
			}
			adm := newAggregateRun(s)
			events := s.follow(adm, "").toEnd(t)
			checkSourceRequests(t, up, tc.want)
			if got := modelNotices(t, events); !slices.Equal(got, tc.notices) {
				t.Fatalf("public notices %v, want %v", got, tc.notices)
			}
			if end := events[len(events)-1].Type; tc.failLast && end != "RUN_ERROR" || !tc.failLast && (end != "RUN_FINISHED" || text(events) != "ready") {
				t.Fatalf("events %s, text %q", types(events), text(events))
			}
			for _, e := range events {
				if strings.Contains(e.Raw, "private-") {
					t.Fatalf("private source in public stream: %s", e.Raw)
				}
			}
		})
	}
}

func TestAggregateSourceResponseTimeout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, policy string
		hold         int
	}{
		{"before first frame", "{max_retries: 0, first_frame_timeout: 1s}", 0},
		{"idle after content", "{max_retries: 0, idle_timeout: 1s}", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := fakeoai.NewGate()
			defer gate.Release()
			up := fakeoai.New(t, fakeoai.Reply{Hold: gate, HoldBefore: tc.hold, Content: []string{"partial", "tail"}}, fakeoai.Text("recovered"))
			s := startServer(t, "server", sqliteEngine.dsn(t), t.TempDir(), "--deploy-config", aggregateRouteConfig(t, up, 100, tc.policy))
			adm := newAggregateRun(s)
			events := s.follow(adm, "").toEnd(t)
			checkSourceRequests(t, up, []string{"private-a", "private-b"})
			h := s.history(adm.Branch)
			if events[len(events)-1].Type != "RUN_FINISHED" || len(modelNotices(t, events)) != 0 || len(h) == 0 || h[len(h)-1].text() != "recovered" {
				t.Fatalf("events %s, history %s", types(events), texts(h))
			}
		})
	}
}

func TestStopActiveAggregateSource(t *testing.T) {
	t.Parallel()
	for _, phase := range []string{"stream", "retry backoff"} {
		t.Run(phase, func(t *testing.T) {
			gate := fakeoai.NewGate()
			defer gate.Release()
			reply, policy := held(gate, "partial", "tail"), retrySourceOnce
			if phase == "retry backoff" {
				reply = fakeoai.Fail(503, "busy")
				policy = "{max_retries: 1, initial_delay: 2m, max_delay: 2m}"
			}
			up := fakeoai.New(t, reply, fakeoai.Text("unexpected backup"))
			s := startServer(t, "server", sqliteEngine.dsn(t), t.TempDir(), "--deploy-config", aggregateRouteConfig(t, up, 100, policy))
			body := message(newAggregateAgent(s), "stop this run")
			var adm admission
			from := time.Now().UTC().Add(-time.Minute)
			s.call(http.MethodPost, "/api/trees", body, http.StatusAccepted, &adm)
			st := s.follow(adm, "")
			if phase == "stream" {
				st.until(t, func(e event) bool { return e.Type == "TEXT_MESSAGE_CONTENT" })
			} else if rows := s.waitUsage(adm.Tree, from, 1); rows[0].Status != "failed" {
				t.Fatalf("expected the first source to have failed: %+v", rows)
			}
			s.call(http.MethodPost, "/api/runs/stop", map[string]any{"key": body["key"]}, http.StatusNoContent, nil)
			es := st.toEndBy(t, time.Now().Add(15*time.Second))
			var run struct{ Outcome struct{ Kind string } }
			s.call(http.MethodGet, "/api/runs/"+adm.Run, nil, http.StatusOK, &run)
			if run.Outcome.Kind != "stopped" || es[len(es)-1].Type != "RUN_FINISHED" || len(modelNotices(t, es)) != 0 {
				t.Fatalf("outcome %s, events %s", run.Outcome.Kind, types(es))
			}
			checkSourceRequests(t, up, []string{"private-a"})
		})
	}
}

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
		if got := text(events); got != strings.ToLower(name) || calls.Load() != int32(i) || len(modelNotices(t, events)) != 0 {
			t.Fatalf("model %s: answer %q, messages calls %d, events %s", name, got, calls.Load(), types(events))
		}
	}
	checkSourceRequests(t, chat, []string{"private-chat", "private-chat"})
}

func TestTargetedPublicSwitchDuringSourceBackoff(t *testing.T) {
	t.Parallel()
	up := fakeoai.New(t, fakeoai.Fail(503, "busy"), fakeoai.Text("selected"))
	cfg := aggregateRouteConfig(t, up, 100, "{max_retries: 1, initial_delay: 2m, max_delay: 2m}")
	s := startServer(t, "server", sqliteEngine.dsn(t), t.TempDir(), "--deploy-config", cfg)
	s.call(http.MethodPost, "/api/v1/providers", map[string]any{"id": "middle", "name": "middle", "api_key": "example-middle", "base_url": up.URL(), "supported_formats": []string{"openai"}}, http.StatusCreated, nil)
	s.call(http.MethodPost, "/api/v1/providers/middle/bindings", map[string]string{"model_id": "published", "override_api_id": "middle"}, http.StatusCreated, nil)
	configurePersonalRoute(s, up, []string{"managed:public", "middle", "personal"})
	from := time.Now().UTC().Add(-time.Minute)
	adm := newAggregateRun(s)
	if rows := s.waitUsage(adm.Tree, from, 1); rows[0].Status != "failed" {
		t.Fatalf("first attempt %+v", rows)
	}
	s.call(http.MethodPost, "/api/v1/sessions/"+adm.Branch+"/switch-channel", map[string]string{"from_provider_id": "managed:public", "provider_id": "personal"}, http.StatusOK, nil)
	events := s.follow(adm, "").toEndBy(t, time.Now().Add(15*time.Second))
	checkSourceRequests(t, up, []string{"private-a", "personal"})
	if text(events) != "selected" || !slices.Equal(modelNotices(t, events), []string{"fallback:public>personal:skipped"}) {
		t.Fatalf("answer %q, notices %v", text(events), modelNotices(t, events))
	}
}
