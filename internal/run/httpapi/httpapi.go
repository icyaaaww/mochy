// Package httpapi is the REST entry of run: posting a message to a branch,
// starting a tree or a fork, continue, send-now, the run queries, the
// stop by the client's own admit key and deleting a branch with its runs. A run known by its Exec is cancelled
// through execution.
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

// maxBody bounds a request body.
const maxBody = 1 << 20

// Handler serves the run routes. Every request must carry the Principal
// identity's middleware put in its ctx.
type Handler struct {
	admission *app.Admission
	sendNow   *app.SendNow
	queries   *app.Queries
	stop      *app.StopByKey
	del       app.DeleteBranch
	mux       *http.ServeMux
}

func New(admission *app.Admission, sendNow *app.SendNow, queries *app.Queries, stop *app.StopByKey, del app.DeleteBranch) *Handler {
	h := &Handler{admission: admission, sendNow: sendNow, queries: queries, stop: stop, del: del, mux: http.NewServeMux()}
	h.mux.HandleFunc("POST /branches/{id}/messages", h.send)
	h.mux.HandleFunc("POST /branches/{id}/send-now", h.sendNowRoute)
	h.mux.HandleFunc("POST /branches/{id}/continue", h.continueRun)
	h.mux.HandleFunc("POST /branches/{id}/regenerate", h.regenerate)
	h.mux.HandleFunc("POST /trees", h.newTree)
	h.mux.HandleFunc("POST /trees/{id}/fork", h.fork)
	h.mux.HandleFunc("GET /runs/active", h.listActive)
	h.mux.HandleFunc("GET /runs/{id}", h.getRun)
	h.mux.HandleFunc("POST /v1/runs/stop", h.stopByKey)
	h.mux.HandleFunc("DELETE /branches/{id}", h.deleteBranch)
	return h
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.mux.ServeHTTP(w, r) }

// errBadRequest marks a request that does not parse or validate.
var errBadRequest = errors.New("bad request")

// status maps a use-case error to its HTTP status. A missing or deleted
// run, branch or tree, and another owner's run, is 404; an admission on
// another owner's branch or tree is 403; a state that forbids the command,
// or a race that outlived its retry, is 409.
func status(err error) int {
	switch {
	case errors.Is(err, errBadRequest), errors.Is(err, kernel.ErrInvalidID),
		errors.Is(err, app.ErrUnsupportedContent), imageErr(err),
		errors.Is(err, domain.ErrNoUserMessage), errors.Is(err, domain.ErrRegenerateNeedsBranch):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, domain.ErrRunNotFound), errors.Is(err, convdomain.ErrBranchDeleted),
		errors.Is(err, convdomain.ErrTreeNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrVersionConflict), errors.Is(err, domain.ErrIdempotencyConflict), errors.Is(err, domain.ErrSlotBusy),
		errors.Is(err, domain.ErrNotContinuable), errors.Is(err, domain.ErrRunFinished),
		errors.Is(err, app.ErrAdmitKeyTaken), errors.Is(err, domain.ErrRunCancelled),
		errors.Is(err, domain.ErrReceiptDelivered):
		return http.StatusConflict
	}
	return http.StatusInternalServerError
}

// imageErr reports a refusal of the admission image rules.
func imageErr(err error) bool {
	for _, e := range []error{domain.ErrImageTooMany, domain.ErrImageTooLarge, domain.ErrImageTotalTooLarge,
		domain.ErrImageMIME, domain.ErrImageMIMERequired, domain.ErrImageEmpty, domain.ErrImageDecode,
		domain.ErrImageFormat, domain.ErrImageKeyForbidden, domain.ErrModelImageUnsupported} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	code := status(err)
	msg := http.StatusText(code)
	switch code {
	case http.StatusInternalServerError:
		slog.ErrorContext(r.Context(), "run/httpapi", "path", r.URL.Path, "err", err)
	case http.StatusBadRequest:
		msg = err.Error()
	}
	writeJSON(w, code, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// principal returns the caller; a request without one is refused, never
// served as anyone.
func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok || p.Owner == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": http.StatusText(http.StatusUnauthorized)})
		return kernel.Principal{}, false
	}
	return p, true
}

// decode reads one JSON object of at most maxBody bytes into v.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%w: body: %v", errBadRequest, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: body: trailing data", errBadRequest)
	}
	return nil
}

func pathID[T kernel.IDType](r *http.Request) (T, error) {
	return kernel.ParseID[T](r.PathValue("id"))
}
