// Package httpapi is the usage REST entry: hourly stats, per-tree and
// per-run totals, the request list and the admin's site summary. Every
// other query is scoped to the caller's Principal.Owner; host mounts the
// handler behind authentication.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/app"
)

// UseCases are the use cases the routes call.
type UseCases struct {
	OwnerStats        *app.OwnerStats
	ConversationUsage *app.ConversationUsage
	RunUsage          *app.RunUsage
	ListRequests      *app.ListRequests
	SiteStats         *app.SiteStats
}

// DefaultLimit is the page size of /requests without ?limit=.
const DefaultLimit = 50

// Handler serves the usage routes under /api/usage. The request ctx must
// carry the Principal identity's middleware put there.
func Handler(u UseCases) http.Handler {
	h := handler{u}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/usage/stats", h.stats)
	mux.HandleFunc("GET /api/usage/trees/{tree}", h.tree)
	mux.HandleFunc("GET /api/usage/runs/{run}", h.run)
	mux.HandleFunc("GET /api/usage/requests", h.requests)
	if u.SiteStats != nil {
		mux.HandleFunc("GET /api/usage/site", h.site)
	}
	return mux
}

type handler struct{ u UseCases }

// errBadRequest is a malformed path or query.
var errBadRequest = errors.New("usage: bad request")

func badRequest(msg string, err error) error {
	if err == nil {
		return fmt.Errorf("%w: %s", errBadRequest, msg)
	}
	return fmt.Errorf("%w: %s: %w", errBadRequest, msg, err)
}

func owner(w http.ResponseWriter, r *http.Request) (kernel.OwnerID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok || p.Owner == "" {
		writeJSON(w, http.StatusUnauthorized, errorJSON{Code: "unauthorized", Message: "no authenticated caller"})
		return "", false
	}
	return p.Owner, true
}

// pathID parses the path value name as an ID of type T.
func pathID[T kernel.IDType](r *http.Request, name string) (T, error) {
	id, err := kernel.ParseID[T](r.PathValue(name))
	if err != nil {
		return "", badRequest(name, err)
	}
	return id, nil
}

// optionalID parses query parameter name; absent is the zero ID.
func optionalID[T kernel.IDType](r *http.Request, name string) (T, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return "", nil
	}
	id, err := kernel.ParseID[T](v)
	if err != nil {
		return "", badRequest(name, err)
	}
	return id, nil
}

// timeRange reads the required RFC 3339 ?from= and ?to=.
func timeRange(r *http.Request) (from, to time.Time, err error) {
	q := r.URL.Query()
	if from, err = time.Parse(time.RFC3339, q.Get("from")); err != nil {
		return time.Time{}, time.Time{}, badRequest("from must be an RFC 3339 time", nil)
	}
	if to, err = time.Parse(time.RFC3339, q.Get("to")); err != nil {
		return time.Time{}, time.Time{}, badRequest("to must be an RFC 3339 time", nil)
	}
	return from.UTC(), to.UTC(), nil
}

func limitQuery(r *http.Request) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return DefaultLimit, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, badRequest("limit must be an integer", nil)
	}
	return n, nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorJSON struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

// writeErr answers err; anything not a bad query is a 500.
func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errBadRequest):
		writeJSON(w, http.StatusBadRequest, errorJSON{Code: "bad_request", Message: err.Error()})
	case errors.Is(err, app.ErrInvalidQuery):
		writeJSON(w, http.StatusBadRequest, errorJSON{Code: "invalid_query", Message: err.Error()})
	case errors.Is(err, app.ErrNotFound):
		writeJSON(w, http.StatusNotFound, errorJSON{Code: "not_found", Message: "not found"})
	case errors.Is(err, identity.ErrNotAdmin):
		writeJSON(w, http.StatusForbidden, errorJSON{Code: "forbidden", Message: "admin access required"})
	default:
		slog.ErrorContext(r.Context(), "usage: request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		writeJSON(w, http.StatusInternalServerError, errorJSON{Code: "internal", Message: "internal error"})
	}
}
