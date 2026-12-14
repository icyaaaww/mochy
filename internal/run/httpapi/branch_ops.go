package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
)

// cancelBranch serves POST /branches/{id}/cancel: cancels the active run on
// the branch and returns 204. An idle branch owned by the caller is an
// idempotent 204; a missing, deleted or foreign branch is 404.
func (h *handler) cancelBranch(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, err := pathID[kernel.BranchID](r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	if h.conv != nil {
		st, err := h.conv.Status(r.Context(), b)
		switch {
		case errors.Is(err, convdomain.ErrBranchNotFound), errors.Is(err, convdomain.ErrBranchDeleted):
			h.writeError(w, r, domain.ErrRunNotFound)
			return
		case err != nil:
			h.writeError(w, r, err)
			return
		case st.Deleted || st.Owner != p.Owner:
			h.writeError(w, r, domain.ErrRunNotFound)
			return
		}
		if h.branches != nil {
			ok, err := h.branches.Exists(r.Context(), p.Owner, b)
			if err != nil {
				h.writeError(w, r, err)
				return
			}
			if !ok {
				h.writeError(w, r, domain.ErrRunNotFound)
				return
			}
		}
	}
	active, err := h.queries.ActiveOnBranch(r.Context(), p, b)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	// A stop from a task panel refers to the execution shown there. A
	// continuation may have taken the slot since the panel was read.
	expected := r.URL.Query().Get("active_id")
	if active == nil || active.Status == app.StatusEnded || expected != "" && expected != string(active.Exec) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := h.exec.Cancel(r.Context(), execapp.CancelCmd{
		Owner:  p.Owner,
		ID:     active.Exec,
		Reason: execdomain.UserStop,
	}); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// switchChannel serves POST /branches/{id}/switch-channel: asks the active or
// latest run on the branch to switch channels immediately via Router.SwitchNow.
func (h *handler) switchChannel(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body struct {
		To   string `json:"to"`
		From string `json:"from"`
	}
	if err := decodeLimit(r, smallBody, &body, true); err != nil {
		h.writeError(w, r, err)
		return
	}
	b, err := pathID[kernel.BranchID](r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	rv, err := h.queries.BranchRun(r.Context(), p, b)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	cfg, err := agentapp.DecodeRunConfig(rv.Config.Body)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	to := strings.TrimSpace(body.To)
	from := strings.TrimSpace(body.From)
	if err := h.router.SwitchNow(r.Context(), p.Owner, b, modeldomain.ModelID(cfg.Model), from, to); err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"channel": to})
}

// branchLeaf serves GET /branches/{id}/leaf: resolves the descendant leaf
// branch to open, preferring running branches over the newest leaf.
func (h *handler) branchLeaf(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	b, err := pathID[kernel.BranchID](r)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	runs, err := h.queries.ListActiveRuns(r.Context(), p, nil)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	running := make(map[kernel.BranchID]bool, len(runs))
	for _, rv := range runs {
		running[rv.Branch] = true
	}
	leaf, err := h.conv.BranchLeaf(r.Context(), p.Owner, b, running)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"branch_id": string(leaf)})
}

// setInboxDelivery serves PATCH /inbox/{item}/delivery: changes when a pending
// turn is delivered ("next_call", "run_end", or "now"). When "now", it also
// takes over the branch's active run so the turn reaches the model immediately.
func (h *handler) setInboxDelivery(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	var body struct {
		Deliver inboxdomain.Delivery `json:"deliver"`
	}
	if err := decodeLimit(r, smallBody, &body, false); err != nil {
		h.writeError(w, r, err)
		return
	}
	if _, err := inboxdomain.ModeOf(body.Deliver); err != nil {
		h.writeError(w, r, fmt.Errorf("%w: deliver must be now, next_call or run_end", inboxdomain.ErrInvalidDelivery))
		return
	}
	id, err := inboxdomain.ParseItemID(r.PathValue("item"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	got, err := h.setDelivery.Do(r.Context(), p, id, body.Deliver)
	if err == nil && body.Deliver == inboxdomain.DeliverNow {
		err = h.sendNow.TakeOver(r.Context(), p, got.Branch())
	}
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, inboxapp.TurnViewOf(r.Context(), h.files, p.Owner, got))
}
