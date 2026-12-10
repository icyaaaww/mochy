package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

type errorJSON struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, errorJSON{Code: "unauthorized", Message: "no authenticated caller"})
	}
	return p, ok
}

// writeErr maps an error once: not found 404, version conflict 409, bad
// request 400; anything else is logged and answered 500.
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrEntryNotFound):
		writeJSON(w, http.StatusNotFound, errorJSON{Code: "not_found", Message: err.Error()})
	case errors.Is(err, domain.ErrVersionConflict):
		writeJSON(w, http.StatusConflict, errorJSON{Code: "conflict", Message: err.Error()})
	case errors.Is(err, errBadRequest), errors.Is(err, domain.ErrInvalidCursor):
		writeJSON(w, http.StatusBadRequest, errorJSON{Code: "bad_request", Message: err.Error()})
	default:
		slog.ErrorContext(r.Context(), "activity: request failed", "path", r.URL.Path, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorJSON{Code: "internal", Message: "internal error"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
