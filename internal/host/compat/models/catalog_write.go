package models

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

const errWindow = "context_window must not be negative"

type createModelBody struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	Description             string          `json:"description"`
	ProviderPriorityEnabled bool            `json:"provider_priority_enabled"`
	ProviderPriority        []priorityEntry `json:"provider_priority"`
	ContextWindow           int             `json:"context_window"`
	ThinkingLevels          json.RawMessage `json:"thinking_levels"`
}

type updateModelBody struct {
	Name                    *string         `json:"name"`
	Description             *string         `json:"description"`
	ProviderPriorityEnabled *bool           `json:"provider_priority_enabled"`
	ProviderPriority        []priorityEntry `json:"provider_priority"`
	ContextWindow           *int            `json:"context_window"` // 0 clears it
	ThinkingLevels          json.RawMessage `json:"thinking_levels"`
}

func (d *deps) createModel(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var b createModelBody
	if !decode(w, r, &b) {
		return
	}
	if b.ID == "" || b.Name == "" {
		fail(w, http.StatusBadRequest, "id and name are required")
		return
	}
	if b.ContextWindow < 0 {
		fail(w, http.StatusBadRequest, errWindow)
		return
	}
	_, ladder, err := ladderField(b.ThinkingLevels)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var caps domain.Capabilities
	if ladder != nil {
		caps = modelapp.UndeclaredCaps(b.ID, b.ContextWindow)
		caps.Thinking = thinkingOf(ladder)
	}
	k, err := d.channelKeys(r.Context(), owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	_, err = d.catalog.CreateModel(r.Context(), modelapp.CreateModelInput{Scope: domain.OwnerScope(owner),
		Key: b.ID, Name: b.Name, Description: b.Description, ContextWindow: b.ContextWindow,
		Priority: domain.Priority{Enabled: b.ProviderPriorityEnabled, Order: priorityOf(b.ID, b.ProviderPriority, k)},
		Caps:     caps})
	switch {
	case errors.Is(err, modelapp.ErrConflict):
		fail(w, http.StatusConflict, "model already exists")
		return
	case errors.Is(err, modelapp.ErrInvalid):
		fail(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		d.internal(w, r, err)
		return
	}
	d.written(w, r, owner, http.StatusCreated, b.ID)
}

func (d *deps) updateModel(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	key := r.PathValue("id")
	v, ok := d.model(w, r, key)
	if !ok {
		return
	}
	var b updateModelBody
	if !decode(w, r, &b) {
		return
	}
	if b.ContextWindow != nil && *b.ContextWindow < 0 {
		fail(w, http.StatusBadRequest, errWindow)
		return
	}
	set, ladder, err := ladderField(b.ThinkingLevels)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	var order []domain.BindingRef
	if b.ProviderPriority != nil {
		k, err := d.channelKeys(r.Context(), owner)
		if err != nil {
			d.internal(w, r, err)
			return
		}
		order = priorityOf(key, b.ProviderPriority, k)
	}
	err = lastWins(v, d.modelNow(r.Context(), owner, key), func(v modelapp.ModelView) error {
		in := modelapp.UpdateModelInput{Scope: v.Scope, ID: v.ID, Version: v.Version, Name: b.Name,
			Description: b.Description, ContextWindow: b.ContextWindow}
		if set {
			caps := v.Caps
			caps.Thinking = thinkingOf(ladder)
			in.Caps = &caps
		}
		if b.ProviderPriorityEnabled != nil || b.ProviderPriority != nil {
			p := v.Priority
			if b.ProviderPriorityEnabled != nil {
				p.Enabled = *b.ProviderPriorityEnabled
			}
			if b.ProviderPriority != nil {
				p.Order = order
			}
			in.Priority = &p
		}
		_, err := d.catalog.UpdateModel(r.Context(), in)
		return err
	})
	switch {
	case errors.Is(err, modelapp.ErrInvalid):
		fail(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, modelapp.ErrNotFound):
		fail(w, http.StatusNotFound, "model not found")
		return
	case errors.Is(err, modelapp.ErrConflict):
		fail(w, http.StatusConflict, "model was changed concurrently")
		return
	case err != nil:
		d.internal(w, r, err)
		return
	}
	d.written(w, r, owner, http.StatusOK, key)
}

func (d *deps) deleteModel(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	key := r.PathValue("id")
	v, ok := d.model(w, r, key)
	if !ok {
		return
	}
	err := lastWins(v, d.modelNow(r.Context(), owner, key), func(v modelapp.ModelView) error {
		return d.catalog.Delete(r.Context(), v.Scope, v.ID, v.Version)
	})
	switch {
	case errors.Is(err, modelapp.ErrNotFound):
		fail(w, http.StatusNotFound, "model not found")
	case err != nil:
		d.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// model reads the caller's model with key; ok is false once the 403, the
// old 404 or a 500 is written.
func (d *deps) model(w http.ResponseWriter, r *http.Request, key string) (modelapp.ModelView, bool) {
	owner, ok := d.owner(w, r)
	if !ok {
		return modelapp.ModelView{}, false
	}
	v, err := d.settings.ModelByKey(r.Context(), owner, key)
	switch {
	case errors.Is(err, modelapp.ErrNotFound) || (err == nil && d.officialModel[key]):
		fail(w, http.StatusNotFound, "model not found")
		return v, false
	case err != nil:
		d.internal(w, r, err)
		return v, false
	}
	return v, true
}

// written answers a model write with the model as the list now shows it.
func (d *deps) written(w http.ResponseWriter, r *http.Request, owner kernel.OwnerID, status int, key string) {
	m, err := d.one(r.Context(), owner, key)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, status, m)
}
