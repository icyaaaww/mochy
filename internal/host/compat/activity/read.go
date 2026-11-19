package activity

import (
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
)

// ackRuns is POST /sessions/{id}/read {run_ids}: the automatic receipt for
// runs the client showed. id is the tree the client calls a conversation,
// or any branch of it (old ResolveBranch read it as a session).
func (d *deps) ackRuns(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in struct {
		RunIDs []string `json:"run_ids"`
	}
	if err := decodeJSON(w, r, &in); err != nil || len(in.RunIDs) > maxRuns {
		http.Error(w, "invalid run_ids", http.StatusBadRequest)
		return
	}
	id := r.PathValue("id")
	_, tree, err := d.locate(r.Context(), p, id)
	if errors.Is(err, kit.ErrNoBranch) {
		tree, err = kit.Thread(id)
		if err != nil {
			err = errors.Join(kit.ErrNoBranch, err)
		}
	}
	if err == nil {
		runs := make([]kernel.RunID, len(in.RunIDs))
		for i, s := range in.RunIDs {
			runs[i] = kernel.RunID(s)
		}
		err = d.ack.Do(r.Context(), p, tree, runs)
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setRead is PUT /sessions/{id}/read {read}: read marks every ended run
// read, unread flags the branch. The body must hold a boolean read: a
// missing, null or mistyped one is 400 and calls nothing
// (code:conversation#23). The answer is the branch's tree.
func (d *deps) setRead(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var in struct {
		Read *bool `json:"read"`
	}
	if err := decodeJSON(w, r, &in); err != nil || in.Read == nil {
		http.Error(w, "read must be a boolean", http.StatusBadRequest)
		return
	}
	b, tree, err := d.locate(r.Context(), p, r.PathValue("id"))
	if err == nil && *in.Read {
		err = d.read.Ended(r.Context(), p, b)
	} else if err == nil {
		err = d.unread.Do(r.Context(), p, b)
	}
	if err != nil {
		d.fail(w, err)
		return
	}
	trees, _, err := d.trees(r.Context(), p)
	if err != nil {
		d.fail(w, err)
		return
	}
	out := map[kernel.TreeID]TreeActivity{}
	if t, ok := trees[tree]; ok {
		out[tree] = t
	}
	kit.JSON(w, http.StatusOK, map[string]any{"activities": out})
}
