package httpapi

import (
	"net/http"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/httpkit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

func registerTasks(mux *http.ServeMux, u *app.Service) {
	mux.HandleFunc("GET /trees/{tree}/tasks", func(w http.ResponseWriter, r *http.Request) {
		serveTree(w, r, func(p kernel.Principal, tree kernel.TreeID) (any, error) {
			return u.TaskPanel(r.Context(), p, tree, r.URL.Query().Get("agents") == "1")
		})
	})
	mux.HandleFunc("POST /trees/{tree}/tasks/{task}/cancel", func(w http.ResponseWriter, r *http.Request) {
		serveTree(w, r, func(p kernel.Principal, tree kernel.TreeID) (any, error) {
			taskID, err := kernel.ParseID[kernel.ExecID](r.PathValue("task"))
			if err != nil {
				return nil, err
			}
			return u.StopTask(r.Context(), p, tree, taskID)
		})
	})
}

func serveTree(w http.ResponseWriter, r *http.Request, fn func(kernel.Principal, kernel.TreeID) (any, error)) {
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
	body, err := fn(p, tree)
	if err != nil {
		fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, body)
}
