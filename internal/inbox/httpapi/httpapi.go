// Package httpapi is the inbox's HTTP entry: the queue and withdrawing an
// item, and the question routes: a root run's pending questions, an
// answer and a presence report. host mounts it behind the identity
// middleware; there is no send route here, run's POST
// /branches/{b}/messages is the only way in (D-inbox-16).
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// UseCases are the handlers' concrete use cases.
type UseCases struct {
	Withdraw  *app.WithdrawItem
	Queue     *app.ListQueue
	Questions *app.Questions
}

// Register adds the inbox routes to mux; the question routes only with
// Questions.
func Register(mux *http.ServeMux, u UseCases) {
	if u.Questions != nil {
		registerQuestions(mux, u.Questions)
	}
	mux.HandleFunc("DELETE /inbox/{item}", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(p kernel.Principal) (any, error) {
			id, err := domain.ParseItemID(r.PathValue("item"))
			if err != nil {
				return nil, err
			}
			return nil, u.Withdraw.Do(r.Context(), p, id)
		})
	})
	mux.HandleFunc("GET /branches/{b}/inbox", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(p kernel.Principal) (any, error) {
			b, err := kernel.ParseID[kernel.BranchID](r.PathValue("b"))
			if err != nil {
				return nil, err
			}
			items, err := u.Queue.Do(r.Context(), p, b)
			return queueView(items), err
		})
	})
}

// serve runs fn for the request's Principal and writes its result: JSON
// with 200, or 204 when there is no body.
func serve(w http.ResponseWriter, r *http.Request, fn func(kernel.Principal) (any, error)) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	body, err := fn(p)
	if err != nil {
		writeError(w, status(err), err.Error())
		return
	}
	if body == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body) // the status is sent; a failed write has no one to tell
}

type errBadBody struct{ err error }

func (e errBadBody) Error() string { return "invalid body: " + e.err.Error() }

func status(err error) int {
	var bad errBadBody
	switch {
	case errors.Is(err, app.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrItemClaimed), errors.Is(err, domain.ErrItemWithdrawn):
		return http.StatusConflict
	case errors.As(err, &bad), errors.Is(err, kernel.ErrInvalidID):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, code int, msg string) {
	if code == http.StatusInternalServerError {
		msg = http.StatusText(code) // internal detail stays in the server
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
