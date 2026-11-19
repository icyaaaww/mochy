package httpapi

import (
	"net/http"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
)

func (h handler) listAgents(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	views, err := h.u.ListAgents.Do(r.Context(), p)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	out := make([]agentJSON, 0, len(views))
	for _, v := range views {
		out = append(out, agentOut(v))
	}
	writeJSON(w, http.StatusOK, map[string][]agentJSON{"agents": out})
}

func (h handler) getAgent(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, err := h.u.GetAgent.Do(r.Context(), p, domain.PresetID(r.PathValue("id")))
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agentOut(v))
}

func (h handler) createPreset(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req createAgentReq
	if !ok || !decode(w, r, &req) {
		return
	}
	v, err := h.u.CreatePreset.Do(r.Context(), p, domain.PresetID(req.ID), req.Spec.spec())
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, agentOut(v))
}

func (h handler) updatePreset(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req updateAgentReq
	if !ok || !decode(w, r, &req) {
		return
	}
	v, err := h.u.UpdatePreset.Do(r.Context(), p, domain.PresetID(r.PathValue("id")), req.Spec.spec(), req.Version)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agentOut(v))
}

func (h handler) deletePreset(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	v, ok := versionQuery(w, r)
	if !ok {
		return
	}
	if err := h.u.DeletePreset.Do(r.Context(), p, domain.PresetID(r.PathValue("id")), v); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) getDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	tree, ok := treeParam(w, r)
	if !ok {
		return
	}
	d, err := h.u.GetDraft.Do(r.Context(), p, tree)
	if err == nil && d == nil {
		err = domain.ErrDraftNotFound
	}
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, draftOut(*d))
}

func (h handler) editDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req editDraftReq
	if !ok || !decode(w, r, &req) {
		return
	}
	tree, ok := treeParam(w, r)
	if !ok {
		return
	}
	d, err := h.u.EditDraft.Do(r.Context(), p, app.EditDraftInput{
		Tree: tree, Base: domain.PresetID(req.Base), Spec: req.Spec.spec(), ExpectedVersion: req.Version,
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, draftOut(d))
}

func (h handler) discardDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	tree, ok := treeParam(w, r)
	if !ok {
		return
	}
	v, ok := versionQuery(w, r)
	if !ok {
		return
	}
	if err := h.u.DiscardDraft.Do(r.Context(), p, tree, v); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h handler) promoteDraft(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req promoteReq
	if !ok || !decode(w, r, &req) {
		return
	}
	tree, ok := treeParam(w, r)
	if !ok {
		return
	}
	v, err := h.u.PromoteDraft.Do(r.Context(), p, tree, req.Version)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, agentOut(v))
}

func (h handler) saveDraftAs(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req saveAsReq
	if !ok || !decode(w, r, &req) {
		return
	}
	tree, ok := treeParam(w, r)
	if !ok {
		return
	}
	v, err := h.u.SaveDraftAs.Do(r.Context(), p, app.SaveDraftAsInput{
		Tree: tree, DraftVersion: req.Version, ID: domain.PresetID(req.ID), Name: req.Name,
	})
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, agentOut(v))
}

func (h handler) listSkills(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	if !ok {
		return
	}
	skills, problems, err := h.u.ListSkills.Do(r.Context(), p)
	if err != nil {
		writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, skillsOut(skills, problems))
}

// reorderReq lists every user preset id in the order to show them.
type reorderReq struct {
	IDs []string `json:"ids"`
}

func (h handler) reorderPresets(w http.ResponseWriter, r *http.Request) {
	p, ok := principal(w, r)
	var req reorderReq
	if !ok || !decode(w, r, &req) {
		return
	}
	order := make([]domain.PresetID, len(req.IDs))
	for i, id := range req.IDs {
		order[i] = domain.PresetID(id)
	}
	if err := h.u.ReorderPresets.Do(r.Context(), p, order); err != nil {
		writeErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
