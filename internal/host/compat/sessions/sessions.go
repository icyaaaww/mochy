// Package sessions is the old frontend's session tree routes over
// conversation: GET /v1/sessions/{id} (a branch's whole visible path in
// the old SessionMessage shape), /tree (the whole tree's messages in one
// response), /leaf (the branch to open), GET and PUT /machine (the
// machine the conversation mounts),
// PATCH {pinned} and DELETE.
// Every {id} is a branch id; a tree id is 404 like any unknown branch.
package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/msg/wire"
	runapp "github.com/mochyai/mochy/internal/run/app"
)

// The use cases the routes call, declared here with only the methods used.
type (
	pinner interface {
		Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, on bool) error
	}
	presets interface {
		Do(ctx context.Context, p kernel.Principal, id agentdomain.PresetID) (agentdomain.PresetView, error)
	}
	items interface {
		Do(ctx context.Context, p kernel.Principal, b kernel.BranchID, seq inboxdomain.Seq) (inboxdomain.Item, error)
	}
	models interface {
		List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	}
)

type deps struct {
	rows     kit.SessionRows
	queries  *runapp.Queries
	branches *actapp.BranchAccess
	pin      pinner
	del      kit.BranchDeleter
	owners   kit.BranchOwners
	presets  presets
	items    items
	models   models
	files    signer
	inline   inliner
	refs     *filesapp.RefService
	registry *wire.Registry
	mount    sessionMachine
	log      *slog.Logger
}

// Register mounts the old session tree routes on mux over s.
func Register(mux *http.ServeMux, s kit.Services) {
	d := &deps{rows: s.Sessions.Rows, queries: s.Queries, branches: s.BranchAccess, pin: s.Sessions.Pin, del: s.Sessions.Delete, owners: kit.Owners{Branches: s.Branches},
		presets: s.Agents.Get, items: s.Inbox.ItemAt, models: s.Models, files: s.Files, registry: s.Registry,
		mount: s.Sessions.Machine, log: s.Log()}
	d.inline, _ = s.Files.(inliner)
	if rp, ok := s.Files.(interface{ Refs() *filesapp.RefService }); ok {
		d.refs = rp.Refs()
	}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/{id}", d.history)
	mux.HandleFunc("GET /v1/sessions/{id}/tree", d.tree)
	mux.HandleFunc("GET /v1/sessions/{id}/leaf", d.leaf)
	mux.HandleFunc("GET /v1/sessions/{id}/machine", d.machine)
	mux.HandleFunc("PUT /v1/sessions/{id}/machine", d.setMachine)
	mux.HandleFunc("PATCH /v1/sessions/{id}", d.patch)
	mux.HandleFunc("DELETE /v1/sessions/{id}", d.remove)
}

// Old errors of the session routes (old internal/api/chat.go getSession
// and writeSessionMutationResult): {"error"} without a code.
var (
	errNotFound  = errors.New("session not found")
	errForbidden = errors.New("forbidden")
	errPinned    = errors.New("pinned must be a boolean")
)

// branch is the caller and the branch {id} names once the caller may
// read it: an unknown, deleted or malformed id is 404, another owner's
// 403, as the old resolveBranch.
func (d *deps) branch(w http.ResponseWriter, r *http.Request) (kernel.Principal, kernel.BranchID, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		kit.JSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthenticated"})
		return p, "", false
	}
	b, err := kit.Session(r.PathValue("id"))
	if err != nil {
		d.fail(w, r, errNotFound)
		return p, "", false
	}
	owner, err := d.owners.BranchOwner(r.Context(), b)
	if err == nil && owner != p.Owner {
		err = errForbidden
	}
	if err == nil && d.branches != nil {
		visible, verr := d.branches.Exists(r.Context(), p.Owner, b)
		if verr != nil {
			err = verr
		} else if !visible {
			err = errNotFound
		}
	}
	if err != nil {
		d.fail(w, r, err)
		return p, "", false
	}
	return p, b, true
}

// fail answers err with the old status and {"error"} body; a store error
// is a 500 whose text stays in the log.
func (d *deps) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errForbidden), errors.Is(err, convdomain.ErrForbidden):
		kit.JSON(w, http.StatusForbidden, map[string]string{"error": errForbidden.Error()})
	case errors.Is(err, errNotFound), errors.Is(err, kit.ErrNoBranch), errors.Is(err, convdomain.ErrBranchNotFound),
		errors.Is(err, convdomain.ErrBranchDeleted), errors.Is(err, convdomain.ErrTreeNotFound),
		errors.Is(err, convdomain.ErrTreeDeleted):
		kit.JSON(w, http.StatusNotFound, map[string]string{"error": errNotFound.Error()})
	case errors.Is(err, errPinned):
		kit.JSON(w, http.StatusBadRequest, map[string]string{"error": errPinned.Error()})
	default:
		d.log.ErrorContext(r.Context(), "compat/sessions: request failed", "path", r.URL.Path, "err", err)
		kit.JSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	}
}

// leaf answers {session_id}: the branch to open for {id}. The owner's
// running branches are read before conversation's snapshot: a run
// starting or ending between the two only changes which branch opens.
func (d *deps) leaf(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.branch(w, r)
	if !ok {
		return
	}
	running := map[kernel.BranchID]bool{}
	views, err := d.queries.ListActiveRuns(r.Context(), p, nil)
	if err == nil {
		for _, rv := range views {
			running[rv.Branch] = true
		}
	}
	var leaf kernel.BranchID
	if err == nil {
		leaf, err = d.rows.BranchLeaf(r.Context(), p.Owner, b, running)
	}
	if err != nil {
		d.fail(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]string{"session_id": string(leaf)})
}

// patch sets the branch's pin from {pinned}, the only field the old route
// read; a body without it is 400 before the id is looked at.
func (d *deps) patch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pinned *bool `json:"pinned"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.Pinned == nil {
		d.fail(w, r, errPinned)
		return
	}
	p, b, ok := d.branch(w, r)
	if !ok {
		return
	}
	if err := d.pin.Do(r.Context(), p.Owner, b, *body.Pinned); err != nil {
		d.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// remove deletes the branch: its run here is stopped and awaited, then the
// delete Tx takes it with its executions and queued input.
func (d *deps) remove(w http.ResponseWriter, r *http.Request) {
	p, b, ok := d.branch(w, r)
	if !ok {
		return
	}
	if err := d.del.Delete(r.Context(), p.Owner, b); err != nil {
		d.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
