// Package tasks is the old background task contract over execution's task
// view: GET /v1/sessions/{id}/tasks lists the session's conversation tree's
// tasks as {tasks: [...]}, POST /v1/sessions/{id}/tasks/{task}/cancel stops
// one and answers its state. Both first resolve the session's branch and
// check its owner, as the old routes did.
package tasks

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/host/compat/stream"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// The use cases the routes call, declared here with only the methods used.
type (
	taskUses interface {
		Tasks(ctx context.Context, p kernel.Principal, tree kernel.TreeID) ([]execapp.TaskView, error)
		StopTask(ctx context.Context, p kernel.Principal, tree kernel.TreeID, id kernel.ExecID) (execapp.TaskView, error)
	}
	treeOf interface {
		Status(ctx context.Context, b kernel.BranchID) (convdomain.BranchStatus, error)
	}
)

type deps struct {
	tasks    taskUses
	trees    treeOf
	branches *actapp.BranchAccess
	owners   kit.BranchOwners
	// runs names a task's run by the client's runId.
	runs kit.Runs
	// streams reads a sub-agent task's stream for its rounds.
	streams stream.ChildReader
	log     *slog.Logger
}

// view is the old task view: execution's, its run named as the client
// names it (Run holds the client's runId, in the old key order), with a
// sub-agent's rounds.
type view struct {
	execapp.TaskView
	// Rounds is a sub-agent's model rounds ended so far.
	Rounds int `json:"rounds,omitempty"`
}

// views are ts with their runs' client ids, each run read once, and
// their rounds.
func (d *deps) views(ctx context.Context, p kernel.Principal, ts ...execapp.TaskView) ([]view, error) {
	out, runs := make([]view, len(ts)), map[kernel.ExecID]string{}
	for i, t := range ts {
		run, ok := runs[t.Run]
		if !ok {
			var err error
			if run, err = d.runID(ctx, t.Run); err != nil {
				return nil, err
			}
			runs[t.Run] = run
		}
		var err error
		if out[i], err = d.view(ctx, p, t, run); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// view is v with run, its run's client id, and its rounds, read from the
// sub-agent's stream (old taskViewColumns); a stream already gone has none.
func (d *deps) view(ctx context.Context, p kernel.Principal, v execapp.TaskView, run string) (view, error) {
	v.Run = kernel.ExecID(run)
	out := view{TaskView: v}
	if v.Tool != runapp.AgentTool || d.streams == nil {
		return out, nil
	}
	n, err := stream.ChildrenOf(d.streams, p).Rounds(ctx, v.ID)
	if errors.Is(err, execapp.ErrNotFound) {
		return out, nil
	}
	out.Rounds = n
	return out, err
}

// runID is run as the old system named it, the client's runId (its admit
// key), as activity and the active runs show it; a run without one keeps
// its native id.
func (d *deps) runID(ctx context.Context, run kernel.ExecID) (string, error) {
	if d.runs == nil || run == "" {
		return string(run), nil
	}
	r, err := d.runs.Get(ctx, kernel.RunID(run))
	switch {
	case errors.Is(err, rundomain.ErrRunNotFound):
		return string(run), nil
	case err != nil:
		return "", err
	case r.AdmitKey != "":
		return string(r.AdmitKey), nil
	}
	return string(run), nil
}

var (
	errForbidden   = errors.New("forbidden")
	errUnavailable = errors.New("background tasks unavailable")
)

// Register mounts the old task routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{trees: s.Branches, branches: s.BranchAccess, owners: kit.Owners{Branches: s.Branches}, runs: s.Runs, log: s.Log()}
	// Unwired use cases stay a nil interface, so the routes answer 503.
	if s.Exec != nil {
		d.tasks, d.streams = s.Exec, s.Exec
	}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/{id}/tasks", d.list)
	mux.HandleFunc("POST /v1/sessions/{id}/tasks/{task}/cancel", d.cancel)
}

func (d *deps) list(w http.ResponseWriter, r *http.Request) {
	p, tree, ok := d.session(w, r)
	if !ok {
		return
	}
	ts, err := d.tasks.Tasks(r.Context(), p, tree)
	if err != nil {
		d.fail(w, err)
		return
	}
	out, err := d.views(r.Context(), p, ts...)
	if err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"tasks": out})
}

func (d *deps) cancel(w http.ResponseWriter, r *http.Request) {
	p, tree, ok := d.session(w, r)
	if !ok {
		return
	}
	id, err := kernel.ParseID[kernel.ExecID](r.PathValue("task"))
	if err != nil {
		d.fail(w, execapp.ErrTaskNotFound)
		return
	}
	v, err := d.tasks.StopTask(r.Context(), p, tree, id)
	if err != nil {
		d.fail(w, err)
		return
	}
	out, err := d.views(r.Context(), p, v)
	if err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, out[0])
}

// session is the caller and the tree of the session's branch, which only
// its owner may address.
func (d *deps) session(w http.ResponseWriter, r *http.Request) (kernel.Principal, kernel.TreeID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return p, "", false
	}
	if d.tasks == nil {
		http.Error(w, errUnavailable.Error(), http.StatusServiceUnavailable)
		return p, "", false
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		d.fail(w, kit.ErrNoBranch)
		return p, "", false
	}
	owner, err := d.owners.BranchOwner(r.Context(), b)
	if err != nil {
		d.fail(w, err)
		return p, "", false
	}
	if owner != p.Owner {
		kit.Error(w, d.log, kit.CodeForbidden, errForbidden)
		return p, "", false
	}
	st, err := d.trees.Status(r.Context(), b)
	switch {
	case err != nil:
		d.fail(w, err)
		return p, "", false
	case st.Deleted:
		d.fail(w, kit.ErrNoBranch)
		return p, "", false
	}
	if d.branches != nil {
		visible, verr := d.branches.Exists(r.Context(), p.Owner, b)
		if verr != nil {
			d.fail(w, verr)
			return p, "", false
		}
		if !visible {
			d.fail(w, kit.ErrNoBranch)
			return p, "", false
		}
	}
	return p, st.Tree, true
}

func (d *deps) fail(w http.ResponseWriter, err error) {
	code := kit.CodeInternal
	if errors.Is(err, kit.ErrNoBranch) || errors.Is(err, execapp.ErrTaskNotFound) {
		code = kit.CodeNotFound
	}
	kit.Error(w, d.log, code, err)
}
