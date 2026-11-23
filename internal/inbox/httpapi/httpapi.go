// Package httpapi is the inbox's HTTP entry: the queue and withdrawing an
// item, and the question routes: a root run's pending questions, an
// answer and a presence report. host mounts it behind the identity
// middleware; there is no send route here, run's POST
// /branches/{b}/messages is the only way in (D-inbox-16).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/inbox/app"
	"github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// UseCases are the handlers' concrete use cases.
type UseCases struct {
	Withdraw  *app.WithdrawItem
	Turns     *app.ListTurns
	Questions *app.Questions
	Files     *filesapp.Keys
	Clock     kernel.Clock
	Branches  *actapp.BranchAccess
}

type queueBody struct {
	Items []app.TurnView `json:"items"`
}

// Register adds the inbox routes to mux; the question routes only with
// Questions.
func Register(mux *http.ServeMux, u UseCases) {
	if u.Questions != nil {
		registerQuestions(mux, u.Questions, u.Clock, u.Branches)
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
	mux.HandleFunc("GET /branches/{id}/inbox", func(w http.ResponseWriter, r *http.Request) {
		serve(w, r, func(p kernel.Principal) (any, error) {
			b, err := kernel.ParseID[kernel.BranchID](r.PathValue("id"))
			if err != nil {
				return nil, err
			}
			if err := checkBranch(r.Context(), u.Branches, p.Owner, b); err != nil {
				return nil, err
			}
			key := domain.IdempotencyKey(r.URL.Query().Get("key"))
			items, err := u.Turns.Do(r.Context(), p, b, key)
			if err != nil {
				return nil, err
			}
			out := make([]app.TurnView, 0, len(items))
			for _, it := range items {
				out = append(out, app.TurnViewOf(r.Context(), u.Files, p.Owner, it))
			}
			return queueBody{Items: out}, nil
		})
	})
}

// checkBranch verifies that branch b exists and belongs to owner when branch
// access reads are wired; missing or foreign branches map to app.ErrNotFound (404).
func checkBranch(ctx context.Context, branches *actapp.BranchAccess, owner kernel.OwnerID, b kernel.BranchID) error {
	if branches == nil {
		return nil
	}
	found, err := branches.Exists(ctx, owner, b)
	if err != nil {
		return err
	}
	if !found {
		return app.ErrNotFound
	}
	return nil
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
