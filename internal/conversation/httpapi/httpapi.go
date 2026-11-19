// Package httpapi is the REST entry of conversation: the tree map, the
// history of a branch path, and the branch title and pin commands.
// Forking a branch from a message and deleting a branch are not here: both
// go through run, which admits the fork and stops the deleted branch's
// runs.
package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/mochyai/mochy/internal/conversation/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

// Handler serves the conversation routes. Every request must carry the
// Principal identity's middleware put in its ctx.
type Handler struct {
	reads     *app.Service
	setTitle  app.SetTitle
	setPinned app.SetPinned
	mux       *http.ServeMux
}

// New serves reads from reads; the commands open their Tx through d.
func New(reads *app.Service, d app.Deps) *Handler {
	h := &Handler{reads: reads, setTitle: app.NewSetTitle(d),
		setPinned: app.NewSetPinned(d), mux: http.NewServeMux()}
	h.mux.HandleFunc("GET /trees/{id}/map", h.treeMap)
	h.mux.HandleFunc("GET /branches/{id}/history", h.history)
	h.mux.HandleFunc("PATCH /branches/{id}", h.patchBranch)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// errBadRequest marks a request that does not parse.
var errBadRequest = errors.New("bad request")

// status maps a use-case error to its HTTP status. A missing, deleted or
// foreign tree or branch is 404; a race that outlived its retries is 409.
func status(err error) int {
	switch {
	case errors.Is(err, errBadRequest), errors.Is(err, kernel.ErrInvalidID), errors.Is(err, app.ErrBadCursor):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrTreeNotFound), errors.Is(err, domain.ErrBranchDeleted),
		errors.Is(err, domain.ErrTreeDeleted):
		return http.StatusNotFound
	case errors.Is(err, app.ErrForkRace), errors.Is(err, domain.ErrMetaVersionConflict):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	code := status(err)
	msg := http.StatusText(code)
	if code == http.StatusInternalServerError {
		slog.ErrorContext(r.Context(), "conversation/httpapi", "path", r.URL.Path, "err", err)
	} else if code == http.StatusBadRequest {
		msg = err.Error()
	}
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// owner returns the caller's Owner; a request without a Principal is
// refused, never served as anyone.
func owner(w http.ResponseWriter, r *http.Request) (kernel.OwnerID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok || p.Owner == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": http.StatusText(http.StatusUnauthorized)})
		return "", false
	}
	return p.Owner, true
}
