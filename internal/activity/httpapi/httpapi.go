// Package httpapi is the activity REST entry: the list, search, and the
// read marks. Each route calls one use
// case; host mounts the handler behind authentication.
package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/activity/app"
)

// UseCases are the use cases the routes call.
type UseCases struct {
	GetList    *app.GetList
	Search     *app.Search
	MarkRead   *app.MarkRead
	MarkUnread *app.MarkUnread
	AckRuns    *app.AckRuns
}

// Handler serves the activity routes. The request ctx must carry the
// Principal identity's middleware put there.
func Handler(u UseCases) http.Handler {
	h := handler{u}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /activity/list", h.list)
	mux.HandleFunc("GET /activity/search", h.search)
	mux.HandleFunc("POST /activity/branches/{id}/read", h.read)
	mux.HandleFunc("POST /activity/branches/{id}/unread", h.unread)
	mux.HandleFunc("POST /activity/trees/{id}/ack", h.ack)
	return mux
}

type handler struct{ u UseCases }

const (
	maxBody      = 64 << 10
	defaultLimit = 20
	maxLimit     = 100
)

var errBadRequest = errors.New("activity: bad request")

// list is GET /activity/list: the whole list, each tree at its version.
func (h handler) list(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	snap, err := h.u.GetList.Do(r.Context(), p)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, app.SnapshotView(snap))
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
