package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

var (
	errUnauthenticated = errors.New("model: not authenticated")
	errBadRequest      = errors.New("model: bad request")
)

// statusOf maps an error to its status and a stable code. Earlier rows win.
var statusOf = []struct {
	err    error
	status int
	code   string
}{
	{errUnauthenticated, http.StatusUnauthorized, "unauthenticated"},
	{identity.ErrNotAdmin, http.StatusForbidden, "forbidden"},
	{errBadRequest, http.StatusBadRequest, "bad_request"},
	{app.ErrNotFound, http.StatusNotFound, "not_found"},
	{domain.ErrBindingNotFound, http.StatusNotFound, "binding_not_found"},
	{app.ErrConflict, http.StatusConflict, "version_conflict"},
	{domain.ErrChannelDeleted, http.StatusConflict, "channel_deleted"},
	{domain.ErrDeployAddress, http.StatusConflict, "deploy_address_fixed"},
	{domain.ErrDuplicateBinding, http.StatusConflict, "duplicate_binding"},
	{domain.ErrNoCandidate, http.StatusConflict, "no_candidate"},
	{domain.ErrNoReadyCandidate, http.StatusConflict, "no_ready_candidate"},
	{domain.ErrUnsupportedFormat, http.StatusBadRequest, "unsupported_format"},
	{domain.ErrInvalidFormat, http.StatusBadRequest, "invalid_format"},
	{domain.ErrInvalidBaseURL, http.StatusBadRequest, "invalid_base_url"},
	{domain.ErrMachineRequired, http.StatusBadRequest, "machine_required"},
	{domain.ErrInvalidLocation, http.StatusBadRequest, "invalid_location"},
	{domain.ErrSystemLocation, http.StatusBadRequest, "system_location"},
	{domain.ErrEnvKeyScope, http.StatusBadRequest, "env_key_scope"},
	{domain.ErrInvalidScope, http.StatusBadRequest, "invalid_scope"},
	{domain.ErrInvalidCredential, http.StatusBadRequest, "invalid_credential"},
	{domain.ErrScopeMismatch, http.StatusBadRequest, "scope_mismatch"},
	{domain.ErrBadOrder, http.StatusBadRequest, "bad_order"},
	{domain.ErrInvalidUpstream, http.StatusBadRequest, "invalid_upstream"},
	{domain.ErrInvalidCapabilities, http.StatusBadRequest, "invalid_capabilities"},
	{domain.ErrInvalidWindow, http.StatusBadRequest, "invalid_context_window"},
	{domain.ErrNameRequired, http.StatusBadRequest, "name_required"},
	{domain.ErrInvalidClientKey, http.StatusBadRequest, "invalid_id"},
	{domain.ErrInvalidFormats, http.StatusBadRequest, "invalid_formats"},
	{domain.ErrBindingFormatsNotSubset, http.StatusBadRequest, "invalid_binding_formats"},
	{domain.ErrInvalidRoutingPolicy, http.StatusBadRequest, "invalid_routing_policy"},
	{app.ErrInvalid, http.StatusBadRequest, "invalid"},
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// writeError answers err. Mapped errors carry their message; an upstream
// answer is 502; anything else is 500 without detail.
func writeError(w http.ResponseWriter, err error) {
	for _, m := range statusOf {
		if errors.Is(err, m.err) {
			writeJSON(w, m.status, errorBody{Code: m.code, Message: err.Error()})
			return
		}
	}
	if up := (*domain.ProbeError)(nil); errors.As(err, &up) {
		writeJSON(w, http.StatusBadGateway, errorBody{Code: "upstream_" + string(up.Kind), Message: up.Error()})
		return
	}
	writeJSON(w, http.StatusInternalServerError, errorBody{Code: "internal", Message: "internal error"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client may be gone; nothing to do
}

// maxBody bounds a request body.
const maxBody = 1 << 20

// decode reads a JSON body into v, rejecting unknown fields.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}
