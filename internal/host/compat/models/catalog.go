package models

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// noTime is created_at and updated_at: the server keeps neither, and the zero time
// is what the old handler wrote for an unset one.
var noTime = time.Time{}.Format(time.RFC3339)

type priorityEntry struct {
	ProviderID string `json:"provider_id"`
	APIModelID string `json:"api_model_id"`
}

type modalitiesOut struct {
	In  []domain.Modality `json:"in"`
	Out []domain.Modality `json:"out"`
}

func modalitiesJSONOf(m domain.Modalities) modalitiesOut {
	out := m.Out
	if len(out) == 0 {
		out = []domain.Modality{domain.ModalityText}
	}
	return modalitiesOut{In: m.In, Out: out}
}

// modelOut is the old CatalogModelResponse.
type modelOut struct {
	ID                      string          `json:"id"`
	Name                    string          `json:"name"`
	Description             string          `json:"description"`
	ProviderPriorityEnabled bool            `json:"provider_priority_enabled"`
	ProviderPriority        []priorityEntry `json:"provider_priority,omitempty"`
	ContextWindow           int             `json:"context_window,omitempty"`
	// ThinkingLevels is the user's ladder, null while the model follows
	// its family; OfficialThinkingLevels is the family's, null for none.
	ThinkingLevels            []kernel.ThinkingLevel    `json:"thinking_levels"`
	OfficialThinkingLevels    []kernel.ThinkingLevel    `json:"official_thinking_levels"`
	Modalities                modalitiesOut             `json:"modalities"`
	SupportsTools             bool                      `json:"supports_tools"`
	OfficialImageCapabilities *domain.ImageCapabilities `json:"official_image_capabilities"`
	Position                  int                       `json:"position"`
	CreatedAt                 string                    `json:"created_at"`
	UpdatedAt                 string                    `json:"updated_at"`
}

// keys maps the owner's channels both ways between id and client key.
type keys struct {
	byID  map[domain.ChannelID]string
	byKey map[string]domain.ChannelID
}

func (d *deps) channelKeys(ctx context.Context, owner kernel.OwnerID) (keys, error) {
	cs, err := d.channels.List(ctx, domain.OwnerScope(owner))
	k := keys{byID: map[domain.ChannelID]string{}, byKey: map[string]domain.ChannelID{}}
	for _, c := range cs {
		k.byID[c.ID], k.byKey[c.Key] = c.Key, c.ID
	}
	return k, err
}

// upstreamOf is the upstream an old (model, override) pair names: no
// override is the model's own id.
func upstreamOf(model, override string) string {
	if override == "" {
		return model
	}
	return override
}

// overrideOf is the inverse of upstreamOf, for a binding's override; a
// priority entry names the upstream itself, as the old catalog stored it.
func overrideOf(model, upstream string) string {
	if upstream == model {
		return ""
	}
	return upstream
}

func modelOutOf(v modelapp.ModelView, pos int, k keys) modelOut {
	eff := domain.EffectiveCapabilities(v.Key, v.Caps)
	out := modelOut{ID: v.Key, Name: v.Name, Description: v.Description, ProviderPriorityEnabled: v.Priority.Enabled,
		ContextWindow: v.ContextWindow, Modalities: modalitiesJSONOf(eff.Modalities),
		SupportsTools: eff.ToolsSupported(), OfficialImageCapabilities: eff.Image,
		Position: pos, CreatedAt: noTime, UpdatedAt: noTime}
	out.ThinkingLevels, out.OfficialThinkingLevels = laddersOut(v.Key, v.ReferenceModel, eff)
	if v.Priority.Order != nil {
		out.ProviderPriority = make([]priorityEntry, 0, len(v.Priority.Order))
	}
	for _, r := range v.Priority.Order {
		out.ProviderPriority = append(out.ProviderPriority,
			priorityEntry{ProviderID: k.byID[r.Channel], APIModelID: r.Upstream})
	}
	return out
}

// priorityOf turns the old entries into binding refs; an entry naming no
// channel of the owner is dropped, as resolution would skip it.
func priorityOf(model string, es []priorityEntry, k keys) []domain.BindingRef {
	if es == nil {
		return nil
	}
	out := make([]domain.BindingRef, 0, len(es))
	for _, e := range es {
		if ch, ok := k.byKey[e.ProviderID]; ok {
			out = append(out, domain.BindingRef{Channel: ch, Upstream: upstreamOf(model, e.APIModelID)})
		}
	}
	return out
}

// listing is the owner's catalog as the old list answered it: by position.
func (d *deps) listing(ctx context.Context, owner kernel.OwnerID) ([]modelOut, error) {
	entries, err := d.catalog.List(ctx, owner)
	if err != nil {
		return nil, err
	}
	k, err := d.channelKeys(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := make([]modelOut, 0, len(entries))
	for _, e := range entries {
		if d.officialModel[e.Key] {
			continue
		}
		v := modelapp.ModelView{ID: e.ID, Key: e.Key, Name: e.Name, ContextWindow: e.ContextWindow, Caps: e.Caps}
		if !e.Scope.IsSystem() {
			if v, err = d.settings.ModelByKey(ctx, owner, e.Key); err != nil {
				return nil, err
			}
		}
		out = append(out, modelOutOf(v, len(out), k))
	}
	return out, nil
}

// one is the listed form of the model with key; it is a read after a
// write, so its position is the one the list shows.
func (d *deps) one(ctx context.Context, owner kernel.OwnerID, key string) (modelOut, error) {
	all, err := d.listing(ctx, owner)
	if err != nil {
		return modelOut{}, err
	}
	for _, m := range all {
		if m.ID == key {
			return m, nil
		}
	}
	return modelOut{}, modelapp.ErrNotFound
}

func (d *deps) listModels(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	out, err := d.listing(r.Context(), owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, out)
}

func (d *deps) resetModels(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	if err := d.settings.ResetCatalog(r.Context(), owner); err != nil {
		d.internal(w, r, err)
		return
	}
	d.listModels(w, r)
}

func (d *deps) reorderModels(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var body struct {
		IDs []string `json:"ids"`
	}
	if !decode(w, r, &body) {
		return
	}
	ids, err := d.withOfficialModels(r.Context(), owner, body.IDs)
	if err == nil {
		err = d.settings.ReorderModels(r.Context(), owner, ids)
	}
	switch {
	case errors.Is(err, modelapp.ErrInvalid):
		fail(w, http.StatusBadRequest, "ids do not match existing models")
	case err != nil:
		d.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// withOfficialModels appends the models only the deployment serves, which
// the old client never sees, after the ids it ordered, in catalog order.
func (d *deps) withOfficialModels(ctx context.Context, owner kernel.OwnerID, ids []string) ([]string, error) {
	if len(d.officialModel) == 0 {
		return ids, nil
	}
	entries, err := d.catalog.List(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(ids)
	for _, e := range entries {
		if d.officialModel[e.Key] && !slices.Contains(out, e.Key) {
			out = append(out, e.Key)
		}
	}
	return out, nil
}
