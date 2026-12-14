// Package activity is the old conversation list contract: GET
// /v1/sessions/activity, its stream /v1/sessions/activity/events, and the
// read marks POST and PUT /v1/sessions/{id}/read (old
// internal/api/activity.go). Errors are the old plain-text bodies.
package activity

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	actdomain "github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// The old limits: a 64 KiB body, at most 500 run ids.
const (
	maxBody = 64 << 10
	maxRuns = 500
)

// The use cases, declared here with only the methods called.
type (
	lister interface {
		Do(ctx context.Context, p kernel.Principal) (actdomain.Snapshot, error)
	}
	watcher interface {
		Watch(ctx context.Context, p kernel.Principal) <-chan actapp.Frame
	}
	reader interface {
		Ended(ctx context.Context, p kernel.Principal, b kernel.BranchID) error
	}
	unreader interface {
		Do(ctx context.Context, p kernel.Principal, b kernel.BranchID) error
	}
	catalog interface {
		List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	}
	acker interface {
		Do(ctx context.Context, p kernel.Principal, t kernel.TreeID, runs []kernel.RunID) error
	}
)

type deps struct {
	list   lister
	feed   watcher
	read   reader
	unread unreader
	ack    acker
	branch kit.BranchTrees
	models catalog
	clk    kernel.Clock
	log    *slog.Logger
}

var errForbidden = errors.New("activity: another owner's branch")

// Register adds the old activity routes to mux.
func Register(mux *http.ServeMux, s kit.Services) {
	a := s.Activity
	d := &deps{list: a.List, read: a.Read, unread: a.Unread, ack: a.Ack, branch: kit.Owners{Branches: s.Branches}, clk: s.Clock, log: s.Log()}
	if s.Models != nil {
		d.models = s.Models
	}
	if a.Feed != nil {
		d.feed = a.Feed
	}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/activity", d.snapshot)
	mux.HandleFunc("GET /v1/sessions/activity/events", d.events)
	mux.HandleFunc("POST /v1/sessions/{id}/read", d.ackRuns)
	mux.HandleFunc("PUT /v1/sessions/{id}/read", d.setRead)
}

func principal(w http.ResponseWriter, r *http.Request) (kernel.Principal, bool) {
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
	}
	return p, ok
}

// fail is the old activityError: 403, 404 or a logged 500.
func (d *deps) fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, errForbidden):
		code = http.StatusForbidden
	case errors.Is(err, kit.ErrNoBranch), errors.Is(err, actdomain.ErrEntryNotFound):
		code = http.StatusNotFound
	default:
		d.log.Error("compat: activity request failed", "err", err)
	}
	http.Error(w, http.StatusText(code), code)
}

// trees is the caller's whole list, by tree; a tree with no listed entry
// is left out, as the old snapshot only had trees with an entry.
func (d *deps) trees(ctx context.Context, p kernel.Principal) (map[kernel.TreeID]TreeActivity, actdomain.Snapshot, error) {
	snap, err := d.list.Do(ctx, p)
	if err != nil {
		return map[kernel.TreeID]TreeActivity{}, actdomain.Snapshot{}, err
	}
	n := d.names(ctx, p.Owner)
	out := map[kernel.TreeID]TreeActivity{}
	for _, t := range snap.Trees {
		if len(t.Items) > 0 {
			out[t.Tree] = n.treeView(t)
		}
	}
	return out, snap, nil
}

// names reads the owner's catalog; a failed read names models by id.
func (d *deps) names(ctx context.Context, owner kernel.OwnerID) names {
	if d.models == nil {
		return nil
	}
	entries, err := d.models.List(ctx, owner)
	if err != nil {
		d.log.WarnContext(ctx, "compat/activity: model list", "err", err)
	}
	return entries
}

func (d *deps) snapshot(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	trees, _, err := d.trees(r.Context(), p)
	if err != nil {
		d.fail(w, err)
		return
	}
	kit.JSON(w, http.StatusOK, map[string]any{"activities": trees})
}

// locate is the caller's branch's tree: errForbidden for another owner's.
func (d *deps) locate(ctx context.Context, p kernel.Principal, id string) (kernel.BranchID, kernel.TreeID, error) {
	b, err := kit.Session(id)
	if err != nil {
		return "", "", errors.Join(kit.ErrNoBranch, err)
	}
	owner, tree, err := d.branch.BranchTree(ctx, b)
	if err != nil {
		return "", "", err
	}
	if owner != p.Owner {
		return "", "", errForbidden
	}
	return b, tree, nil
}

// decodeJSON reads one JSON body as the old handlers did.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v)
}
