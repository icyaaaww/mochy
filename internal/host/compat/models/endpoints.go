package models

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/model/domain"
)

// endpointJSON is the old biz.Endpoint: where a provider sends one request
// format (main #157).
type endpointJSON struct {
	Mode string `json:"mode"`
	URL  string `json:"url"`
}

// endpointsOut is the old endpointsOf: {} rather than null when none,
// keyed by the old format names.
func endpointsOut(e domain.Endpoints) map[string]endpointJSON {
	out := make(map[string]endpointJSON, len(e))
	for f, ep := range e {
		out[oldFormat(f)] = endpointJSON{Mode: string(ep.Mode), URL: ep.URL}
	}
	return out
}

func endpointsIn(in map[string]endpointJSON) domain.Endpoints {
	out := make(domain.Endpoints, len(in))
	for f, ep := range in {
		out[newFormats([]string{f})[0]] = domain.Endpoint{Mode: domain.EndpointMode(ep.Mode), URL: ep.URL}
	}
	return out
}

// endpointsField reads an update's endpoints: absent or null keeps them
// (nil), {} clears them, a map replaces them; ok is false once the old 400
// is written.
func endpointsField(w http.ResponseWriter, raw json.RawMessage) (*domain.Endpoints, bool) {
	if raw == nil {
		return nil, true
	}
	var in map[string]endpointJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return nil, false
	}
	if in == nil {
		return nil, true
	}
	e := endpointsIn(in)
	return &e, true
}

// invalidEndpoints is the old 422 for endpoints the channel refuses.
func invalidEndpoints(w http.ResponseWriter, err error) {
	detail := strings.TrimPrefix(err.Error(), domain.ErrInvalidEndpoints.Error()+": ")
	kit.JSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid_endpoints", "detail": detail})
}
