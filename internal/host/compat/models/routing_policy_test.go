package models

import (
	"net/http"
	"strings"
	"testing"
)

func TestCompatRoutingPolicyRoutes(t *testing.T) {
	a := newAPI(t)

	// GET returns the full 4-field default routing policy.
	code, body := call(t, a.h, http.MethodGet, "/v1/routing-policy", "")
	if code != http.StatusOK || strings.TrimSpace(body) != `{"sticky_ttl_sec":300,"slow_ttft_sec":20,"slow_ttft_auto":false,"first_frame_timeout_sec":120}` {
		t.Fatalf("GET default = %d %s", code, body)
	}

	// PUT partial patch updates only specified fields and returns full 4-field object.
	code, body = call(t, a.h, http.MethodPut, "/v1/routing-policy", `{"sticky_ttl_sec":1800,"slow_ttft_auto":true}`)
	if code != http.StatusOK || strings.TrimSpace(body) != `{"sticky_ttl_sec":1800,"slow_ttft_sec":20,"slow_ttft_auto":true,"first_frame_timeout_sec":120}` {
		t.Fatalf("PUT patch = %d %s", code, body)
	}

	// Subsequent GET reflects the persisted update.
	code, body = call(t, a.h, http.MethodGet, "/v1/routing-policy", "")
	if code != http.StatusOK || strings.TrimSpace(body) != `{"sticky_ttl_sec":1800,"slow_ttft_sec":20,"slow_ttft_auto":true,"first_frame_timeout_sec":120}` {
		t.Fatalf("GET after patch = %d %s", code, body)
	}

	// PUT explicit zeros and false are serialized without omission.
	code, body = call(t, a.h, http.MethodPut, "/v1/routing-policy", `{"sticky_ttl_sec":0,"slow_ttft_sec":0,"slow_ttft_auto":false,"first_frame_timeout_sec":0}`)
	if code != http.StatusOK || strings.TrimSpace(body) != `{"sticky_ttl_sec":0,"slow_ttft_sec":0,"slow_ttft_auto":false,"first_frame_timeout_sec":0}` {
		t.Fatalf("PUT zeros = %d %s", code, body)
	}

	// A provider with client key "routing-policy" is not shadowed on PUT /v1/providers/{id}.
	if err := a.s.ch.SetClientKey("routing-policy"); err != nil {
		t.Fatal(err)
	}
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/routing-policy", `{"name":"Renamed"}`)
	if code != http.StatusOK || !strings.Contains(body, `"id":"routing-policy"`) || !strings.Contains(body, `"name":"Renamed"`) {
		t.Fatalf("PUT provider id routing-policy = %d %s", code, body)
	}

	// Invalid requests return 400 with {"error": "..."}.
	bad := []struct {
		name, raw string
	}{
		{"empty object", `{}`},
		{"null field only", `{"sticky_ttl_sec":null}`},
		{"unknown field", `{"sticky_ttl_sec":600,"extra":1}`},
		{"trailing json", `{"sticky_ttl_sec":600}{}`},
		{"malformed", `{`},
		{"out of bounds", `{"sticky_ttl_sec":29}`},
		{"hard <= slow", `{"slow_ttft_sec":30,"first_frame_timeout_sec":25}`},
		{"hard <= default slow on fresh user", `{"slow_ttft_sec":20,"first_frame_timeout_sec":15}`},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			code, body := call(t, a.h, http.MethodPut, "/v1/routing-policy", tt.raw)
			if code != http.StatusBadRequest || !strings.Contains(body, `"error":`) {
				t.Fatalf("%s: %d %s, want 400 with error field", tt.name, code, body)
			}
		})
	}
}

func TestCompatProviderRoutingPolicyField(t *testing.T) {
	a := newAPI(t)

	// GET /v1/providers omits routing_policy when empty.
	code, body := call(t, a.h, http.MethodGet, "/v1/providers", "")
	if code != http.StatusOK || strings.Contains(body, `"routing_policy"`) {
		t.Fatalf("GET providers without overrides = %d %s", code, body)
	}

	// PUT sets per-channel overrides.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p",
		`{"routing_policy":{"sticky_ttl_sec":1800,"slow_ttft_auto":true}}`)
	if code != http.StatusOK || !strings.Contains(body, `"routing_policy":{"sticky_ttl_sec":1800,"slow_ttft_auto":true}`) {
		t.Fatalf("PUT set overrides = %d %s", code, body)
	}

	// PUT omitting routing_policy preserves existing overrides.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"name":"p2"}`)
	if code != http.StatusOK || !strings.Contains(body, `"routing_policy":{"sticky_ttl_sec":1800,"slow_ttft_auto":true}`) {
		t.Fatalf("PUT omit dropped overrides = %d %s", code, body)
	}

	// PUT with routing_policy: null also preserves existing overrides.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"routing_policy":null}`)
	if code != http.StatusOK || !strings.Contains(body, `"routing_policy":{"sticky_ttl_sec":1800,"slow_ttft_auto":true}`) {
		t.Fatalf("PUT null dropped overrides = %d %s", code, body)
	}

	// PUT with a partial override object replaces the entire channel override set.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"routing_policy":{"slow_ttft_sec":0}}`)
	if code != http.StatusOK || !strings.Contains(body, `"routing_policy":{"slow_ttft_sec":0}`) || strings.Contains(body, `"sticky_ttl_sec"`) {
		t.Fatalf("PUT replace overrides = %d %s", code, body)
	}

	// PUT with {} clears all overrides and omits routing_policy from JSON.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"routing_policy":{}}`)
	if code != http.StatusOK || strings.Contains(body, `"routing_policy"`) {
		t.Fatalf("PUT clear overrides = %d %s", code, body)
	}

	// Invalid bounds and unknown fields inside routing_policy return 400.
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"routing_policy":{"sticky_ttl_sec":10}}`)
	if code != http.StatusBadRequest || !strings.Contains(body, `"error":`) {
		t.Fatalf("PUT invalid bounds = %d %s, want 400", code, body)
	}
	code, body = call(t, a.h, http.MethodPut, "/v1/providers/p", `{"routing_policy":{"bad":1}}`)
	if code != http.StatusBadRequest || !strings.Contains(body, `"error":`) {
		t.Fatalf("PUT unknown field = %d %s, want 400", code, body)
	}
}

func TestCompatCreateProviderRoutingPolicy(t *testing.T) {
	w, send := writeAPI(t)

	// Create with valid routing_policy forwards overrides to app.Channels.Create.
	code, body := send(http.MethodPost, "/v1/providers", map[string]any{
		"id":             "custom",
		"name":           "Custom",
		"base_url":       "https://custom.test/v1",
		"routing_policy": map[string]any{"sticky_ttl_sec": 600, "first_frame_timeout_sec": 0},
	})
	if code != http.StatusCreated {
		t.Fatalf("create = %d %s, want 201", code, body)
	}
	if len(w.created) != 1 {
		t.Fatalf("created = %d, want 1", len(w.created))
	}
	ov := w.created[0].RoutingOverrides
	if ov.StickyTTLSec == nil || *ov.StickyTTLSec != 600 || ov.FirstFrameTimeoutSec == nil || *ov.FirstFrameTimeoutSec != 0 {
		t.Fatalf("created overrides = %+v", ov)
	}

	// Create with unknown field in routing_policy returns 400 before calling Create.
	code, body = send(http.MethodPost, "/v1/providers", map[string]any{
		"id":             "bad",
		"name":           "Bad",
		"base_url":       "https://bad.test/v1",
		"routing_policy": map[string]any{"typo": 1},
	})
	if code != http.StatusBadRequest {
		t.Fatalf("create unknown field = %d %s, want 400", code, body)
	}
	if len(w.created) != 1 {
		t.Fatalf("invalid create reached Channels.Create")
	}

	// Create with out-of-range routing_policy maps domain.ErrInvalidRoutingPolicy to 400.
	code, body = send(http.MethodPost, "/v1/providers", map[string]any{
		"id":             "badbounds",
		"name":           "BadBounds",
		"base_url":       "https://bad.test/v1",
		"routing_policy": map[string]any{"sticky_ttl_sec": 10},
	})
	if code != http.StatusBadRequest || !strings.Contains(body, `"error":`) {
		t.Fatalf("create invalid bounds = %d %s, want 400", code, body)
	}
	if len(w.created) != 1 {
		t.Fatalf("invalid bounds create was stored")
	}
}
