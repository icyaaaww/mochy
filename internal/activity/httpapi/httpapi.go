// Package httpapi is the activity REST entry: the list, search, and the
// read marks. Each route calls one use
// case; host mounts the handler behind authentication.
package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/activity/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// UseCases are the use cases the routes call.
type UseCases struct {
	GetList    *app.GetList
	Search     *app.Search
	MarkRead   *app.MarkRead
	MarkUnread *app.MarkUnread
	AckRuns    *app.AckRuns
}

// Register adds the activity routes to mux. The request ctx must carry the
// Principal identity's middleware put there.
func Register(mux *http.ServeMux, u UseCases) {
	h := handler{u}
	mux.HandleFunc("GET /activity/list", h.list)
	mux.HandleFunc("GET /activity/search", h.search)
	mux.HandleFunc("POST /activity/branches/{id}/read", h.read)
	mux.HandleFunc("POST /activity/branches/{id}/unread", h.unread)
	mux.HandleFunc("POST /activity/trees/{id}/ack", h.ack)
}

type handler struct{ u UseCases }

const (
	maxBody      = 64 << 10
	defaultLimit = 20
	maxLimit     = 100
)

var errBadRequest = errors.New("activity: bad request")

// list is GET /activity/list:
//   - no params: the whole list, each tree at its version (backward compatible)
//   - ?tree=<id>: a single tree (or empty map if not found/not owned)
//   - ?limit=&after=: keyset-paginated trees with optional next_cursor
func (h handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	hasTree := q.Has("tree")
	hasLimit := q.Has("limit")
	hasAfter := q.Has("after")

	switch {
	case hasTree && (hasLimit || hasAfter):
		writeErr(w, r, errors.Join(errBadRequest, errors.New("tree cannot be combined with limit or after")))
		return
	case hasTree:
		tree, err := kernel.ParseID[kernel.TreeID](q.Get("tree"))
		if err != nil {
			writeErr(w, r, errors.Join(errBadRequest, err))
			return
		}
		views, err := h.u.GetList.Tree(r.Context(), p, tree)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, app.TreesView(views))
		return
	case hasLimit || hasAfter:
		limit, err := parsePageLimit(q.Get("limit"))
		if err != nil {
			writeErr(w, r, err)
			return
		}
		var after *domain.TreeCursor
		if raw := q.Get("after"); raw != "" {
			c, err := app.ParseCursor(raw)
			if err != nil {
				writeErr(w, r, err)
				return
			}
			after = &c
		}
		snap, err := h.u.GetList.Page(r.Context(), p, after, limit)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeSnapshot(w, r, snap)
		return
	default:
		snap, err := h.u.GetList.Do(r.Context(), p)
		if err != nil {
			writeErr(w, r, err)
			return
		}
		writeSnapshot(w, r, snap)
	}
}

func parsePageLimit(raw string) (int, error) {
	if raw == "" {
		return app.DefaultPageLimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 0, errors.Join(errBadRequest, errors.New("limit must be a positive integer"))
	}
	if n > app.MaxPageLimit {
		return app.MaxPageLimit, nil
	}
	return n, nil
}

func (h handler) search(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	q := r.URL.Query().Get("q")
	limit := defaultLimit
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > maxLimit {
			writeErr(w, r, errors.Join(errBadRequest, errors.New("limit out of range")))
			return
		}
		limit = n
	}
	if q == "" {
		writeErr(w, r, errors.Join(errBadRequest, errors.New("q is empty")))
		return
	}
	items, err := h.u.Search.Do(r.Context(), p, q, limit)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Branches []app.ItemJSON `json:"branches"`
	}{app.ItemsView(items)})
}

func writeSnapshot(w http.ResponseWriter, r *http.Request, snap domain.Snapshot) {
	v, err := app.SnapshotView(snap)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
