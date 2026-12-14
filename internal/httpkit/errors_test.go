package httpkit_test

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/testkit"
)

// WriteJSON writes the status and the value.
func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	httpkit.WriteJSON(rec, http.StatusAccepted, map[string]int{"n": 1})
	if rec.Code != http.StatusAccepted || rec.Header().Get("Content-Type") != "application/json" || rec.Body.String() != "{\"n\":1}\n" {
		t.Fatalf("got %d %q %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
}

// A value that does not encode is a 500 with the error body, not an empty
// answer under the caller's status.
func TestWriteJSONUnencodable(t *testing.T) {
	logs := testkit.CaptureLogs(t)
	rec := httptest.NewRecorder()
	httpkit.WriteJSON(rec, http.StatusOK, map[string]float64{"avg": math.NaN()})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got["error"] != "internal_server_error" || got["message"] != "Internal Server Error" || !strings.Contains(logs.String(), "NaN") {
		t.Fatalf("body %s, err %v, log %s", rec.Body, err, logs)
	}
}
