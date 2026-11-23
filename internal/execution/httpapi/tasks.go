package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
)

type tasksBody struct {
	Tasks []app.TaskView `json:"tasks"`
}

func registerTasks(mux *http.ServeMux, u *app.Service) {
	mux.HandleFunc("GET /trees/{tree}/tasks", func(w http.ResponseWriter, r *http.Request) {
		serveTree(w, r, func(p kernel.Principal, tree kernel.TreeID) (any, error) {
			ts, err := u.Tasks(r.Context(), p, tree)
			if err != nil {
				return nil, err
			}
			if ts == nil {
				ts = []app.TaskView{}
			}
			return tasksBody{Tasks: ts}, nil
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
		writeError(w, statusOf(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body) // the status is sent; a failed write has no one to tell
}
