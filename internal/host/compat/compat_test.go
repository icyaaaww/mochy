package compat_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mochyai/mochy/internal/host/compat"
	"github.com/mochyai/mochy/internal/host/compat/kit"
)

func TestUnknownPathIsJSONNotFound(t *testing.T) {
	h := compat.Handler(kit.Services{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/nope"},
		{http.MethodPost, "/v1/unknown"},
		{http.MethodDelete, "/"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s %s: %v (%q)", tc.method, tc.path, err, rec.Body.String())
		}
		if rec.Code != http.StatusNotFound || body["code"] != kit.CodeNotFound {
			t.Fatalf("%s %s = %d %v, want 404 NOT_FOUND", tc.method, tc.path, rec.Code, body)
		}
	}
}
