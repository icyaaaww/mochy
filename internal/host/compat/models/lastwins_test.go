package models

import (
	"net/http"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/model/domain"
)

// Old model_repo.go Update/Delete and provider_repo.go carry no version:
// a write that races another reads the row afresh in its transaction and
// succeeds, the later write staying. The old frontend never retries a 409
// or 500, so a lost CAS here re-reads and redoes the change.
func TestUnversionedWritesLastWins(t *testing.T) {
	cases := []struct {
		name, method, path string
		body               any
		code               int
	}{
		{"rename model", http.MethodPut, "/v1/models/m", map[string]any{"name": "later"}, http.StatusOK},
		{"delete model", http.MethodDelete, "/v1/models/plain", nil, http.StatusNoContent},
		{"update provider", http.MethodPut, "/v1/providers/p", map[string]any{"enabled": false}, http.StatusOK},
		{"bind", http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "m", "supported_formats": []string{"openai"}}, http.StatusCreated},
		{"bind unlinked", http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "", "override_api_id": "x"}, http.StatusCreated},
		{"delete provider", http.MethodDelete, "/v1/providers/p", nil, http.StatusNoContent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newAPI(t)
			a.s.conflicts = 2
			a.expect(t, c.method, c.path, c.body, c.code)
		})
	}
}

// After a bound model's binding exists, changing and removing it also
// win over a concurrent writer.
func TestUnversionedBindingWritesLastWins(t *testing.T) {
	a := newAPI(t)
	a.expect(t, http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "m", "supported_formats": []string{"openai"}}, http.StatusCreated)
	a.expect(t, http.MethodPost, "/v1/providers/p/bindings", map[string]any{"model_id": "", "override_api_id": "x"}, http.StatusCreated)
	for _, c := range []struct {
		method, path string
		body         any
		code         int
	}{
		{http.MethodPut, "/v1/providers/p/bindings/m", map[string]any{"supported_formats": []string{"anthropic"}}, http.StatusOK},
		{http.MethodPut, "/v1/providers/p/bindings/?override_api_id=x", map[string]any{"supported_formats": []string{"anthropic"}}, http.StatusOK},
		{http.MethodDelete, "/v1/providers/p/bindings/m", nil, http.StatusNoContent},
		{http.MethodDelete, "/v1/providers/p/bindings/?override_api_id=x", nil, http.StatusNoContent},
	} {
		a.s.conflicts = 2
		a.expect(t, c.method, c.path, c.body, c.code)
	}
}

// Old model_handler.go:180-182: an update assigns any name it is given,
// the empty one too; only a create needs one.
func TestRenameModelEmpty(t *testing.T) {
	a := newAPI(t)
	a.expect(t, http.MethodPut, "/v1/models/m", map[string]any{"name": ""}, http.StatusOK)
	if got := a.s.models["m"].Name(); got != "" {
		t.Fatalf("name = %q", got)
	}
}

// A provider PUT that changes base_url, enabled and api_key commits once so no
// concurrent call observes the new URL paired with the old key, and a rejected
// update leaves none of the fields half-applied.
func TestUpdateProviderAtomic(t *testing.T) {
	a := newAPI(t)
	a.s.conflicts = 2
	raw := a.expect(t, http.MethodPut, "/v1/providers/p", map[string]any{
		"base_url": "https://next.test/v1",
		"enabled":  false,
		"api_key":  "sk-next-9999",
	}, http.StatusOK)
	if a.s.ch.Version() != 1 || a.s.ch.BaseURL() != "https://next.test/v1" ||
		a.s.ch.State() != domain.StateDisabled || !a.s.ch.HasKey() || a.s.ch.KeyHint() != "9999" {
		t.Fatalf("after atomic update: %+v", a.s.ch.Snapshot())
	}
	if !strings.Contains(raw, `"has_api_key":true`) || !strings.Contains(raw, `"enabled":false`) {
		t.Fatalf("response = %s", raw)
	}

	a.expect(t, http.MethodPut, "/v1/providers/p", map[string]any{
		"base_url":  "https://leaked.test/v1",
		"enabled":   true,
		"api_key":   "sk-bad-0000",
		"endpoints": map[string]any{"google": map[string]any{"mode": "base", "url": "https://relay.test"}},
	}, http.StatusUnprocessableEntity)
	if a.s.ch.Version() != 1 || a.s.ch.BaseURL() != "https://next.test/v1" ||
		a.s.ch.State() != domain.StateDisabled || a.s.ch.KeyHint() != "9999" {
		t.Fatalf("failed update left partial state: %+v", a.s.ch.Snapshot())
	}

	raw = a.expect(t, http.MethodPut, "/v1/providers/p", map[string]any{
		"base_url": "https://cleared.test/v1",
		"enabled":  true,
		"api_key":  "",
	}, http.StatusOK)
	if a.s.ch.Version() != 2 || a.s.ch.HasKey() || a.s.ch.State() != domain.StateEnabled ||
		a.s.ch.BaseURL() != "https://cleared.test/v1" || !strings.Contains(raw, `"has_api_key":false`) {
		t.Fatalf("after clear key update: %+v, raw = %s", a.s.ch.Snapshot(), raw)
	}
}
