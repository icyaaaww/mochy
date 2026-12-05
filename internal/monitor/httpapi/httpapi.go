// Package httpapi is the monitor's HTTP entry: the session panel lists a
// conversation's monitors and cancels one. Both are the principal's own,
// reached through the user's conversation (root tree) the panel shows.
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
)

type listBody struct {
	Monitors []domain.View `json:"monitors"`
}

// Register adds the monitor routes to mux.
func Register(mux *http.ServeMux, svc *app.Service) {
	mux.HandleFunc("GET /trees/{tree}/monitors", func(w http.ResponseWriter, r *http.Request) {
		serveTree(w, r, func(reach domain.Reach) (any, error) {
			ms, err := svc.List(r.Context(), reach)
			if err != nil {
				return nil, err
			}
			body := listBody{Monitors: make([]domain.View, 0, len(ms))}
			for _, m := range ms {
				body.Monitors = append(body.Monitors, m.View())
			}
			return body, nil
		})
	})
	mux.HandleFunc("POST /trees/{tree}/monitors/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		serveTree(w, r, func(reach domain.Reach) (any, error) {
			m, err := svc.Stop(r.Context(), reach, domain.ID(r.PathValue("id")))
			if err != nil {
				return nil, err
			}
			return m.View(), nil
		})
	})
}

// serveTree answers with fn's body for the principal's reach over the
// conversation {tree}: only monitors of that owner whose root tree it is.
func serveTree(w http.ResponseWriter, r *http.Request, fn func(domain.Reach) (any, error)) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "unauthenticated")
		return
	}
	tree, err := kernel.ParseID[kernel.TreeID](r.PathValue("tree"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	body, err := fn(domain.Reach{Owner: p.Owner, Tree: tree, Root: true})
	if err != nil {
		writeError(w, statusOf(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body) // the status is sent; a failed write has no one to tell
}

func statusOf(err error) int {
	if errors.Is(err, store.ErrNotFound) {
		return http.StatusNotFound
	}
	return http.StatusInternalServerError
}

func writeError(w http.ResponseWriter, code int, msg string) {
	switch code {
	case http.StatusInternalServerError:
		msg = http.StatusText(code) // internal detail stays in the server
	case http.StatusNotFound:
		msg = "monitor not found"
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
