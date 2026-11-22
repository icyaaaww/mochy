package models

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// The old execution modes.
const (
	modeServer  = "server"
	modeClient  = "client"
	modeMachine = "machine"
)

type bindingOut struct {
	ModelID          string   `json:"model_id"`
	OverrideAPIID    string   `json:"override_api_id,omitempty"`
	SupportedFormats []string `json:"supported_formats"`
}

// providerOut is the old ProviderResponse; it never carries the key.
type providerOut struct {
	ID string `json:"id"`
	// PresetID is the known channel at BaseURL (main #161).
	PresetID         string   `json:"preset_id,omitempty"`
	Name             string   `json:"name"`
	Enabled          bool     `json:"enabled"`
	ExecutionMode    string   `json:"execution_mode"`
	MachineID        string   `json:"machine_id,omitempty"`
	InlineImages     bool     `json:"inline_images"`
	BaseURL          string   `json:"base_url"`
	HasAPIKey        bool     `json:"has_api_key"`
	SupportedFormats []string `json:"supported_formats"`
	// Endpoints is never null (old endpointsOf).
	Endpoints     map[string]endpointJSON  `json:"endpoints"`
	RoutingPolicy *domain.RoutingOverrides `json:"routing_policy,omitempty"`
	Bindings      []bindingOut             `json:"bindings"`
	Position      int                      `json:"position"`
	CreatedAt     string                   `json:"created_at"`
	UpdatedAt     string                   `json:"updated_at"`
}

func unlinkedOut(u domain.UnlinkedBinding) bindingOut {
	return bindingOut{OverrideAPIID: u.Upstream, SupportedFormats: oldFormats(u.Formats.Formats())}
}

func bindingOutOf(model string, b domain.ModelBinding) bindingOut {
	return bindingOut{ModelID: model, OverrideAPIID: overrideOf(model, b.Upstream),
		SupportedFormats: oldFormats(b.Formats.Formats())}
}

// providerOutOf lists the channel's unlinked ids first, as bindings with an
// empty model_id (main #154), then bs.
func providerOutOf(c modelapp.ChannelView, pos int, bs []bindingOut) providerOut {
	all := make([]bindingOut, 0, len(c.Unlinked)+len(bs))
	for _, u := range c.Unlinked {
		all = append(all, unlinkedOut(u))
	}
	bs = append(all, bs...)
	var rp *domain.RoutingOverrides
	if !c.RoutingOverrides.Empty() {
		ov := c.RoutingOverrides
		rp = &ov
	}
	return providerOut{ID: c.Key, PresetID: presetID(c.BaseURL), Name: c.Name, Enabled: c.State == domain.StateEnabled,
		ExecutionMode: modeOf(c.Location.Kind), MachineID: string(c.Location.Machine), InlineImages: c.InlineImages,
		BaseURL: c.BaseURL, HasAPIKey: c.HasKey, SupportedFormats: oldFormats(c.Formats),
		Endpoints: endpointsOut(c.Endpoints), RoutingPolicy: rp, Bindings: bs,
		Position: pos, CreatedAt: noTime, UpdatedAt: noTime}
}

// providers is the owner's providers in the global channel order, each
// with the catalog bindings it serves; the deployment's channels are not
// listed but keep their place, so a position is the index in that order,
// the space the official channels' positions share (old position column).
func (d *deps) providers(ctx context.Context, owner kernel.OwnerID) ([]providerOut, error) {
	order, err := d.settings.ChannelOrder(ctx, owner)
	if err != nil {
		return nil, err
	}
	cs, err := d.channels.List(ctx, domain.OwnerScope(owner))
	if err != nil {
		return nil, err
	}
	binds, err := d.bindingsByChannel(ctx, owner)
	if err != nil {
		return nil, err
	}
	byKey := map[string]modelapp.ChannelView{}
	for _, c := range cs {
		byKey[c.Key] = c
	}
	out := []providerOut{}
	for i, key := range order {
		c, ok := byKey[key]
		if !ok {
			continue
		}
		out = append(out, providerOutOf(c, i, binds[c.ID]))
	}
	return out, nil
}

// bindingsByChannel lists every binding of the owner's catalog by channel,
// in catalog order.
func (d *deps) bindingsByChannel(ctx context.Context, owner kernel.OwnerID) (map[domain.ChannelID][]bindingOut, error) {
	entries, err := d.catalog.List(ctx, owner)
	if err != nil {
		return nil, err
	}
	out := map[domain.ChannelID][]bindingOut{}
	for _, e := range entries {
		if e.Scope.IsSystem() {
			continue
		}
		v, err := d.settings.ModelByKey(ctx, owner, e.Key)
		if err != nil {
			return nil, err
		}
		for _, b := range v.Bindings {
			out[b.Channel] = append(out[b.Channel], bindingOutOf(v.Key, b))
		}
	}
	return out, nil
}

// provider is the listed form of the provider with key.
func (d *deps) provider(ctx context.Context, owner kernel.OwnerID, key string) (providerOut, error) {
	all, err := d.providers(ctx, owner)
	if err != nil {
		return providerOut{}, err
	}
	if i := slices.IndexFunc(all, func(p providerOut) bool { return p.ID == key }); i >= 0 {
		return all[i], nil
	}
	return providerOut{}, modelapp.ErrNotFound
}

func (d *deps) listProviders(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	out, err := d.providers(r.Context(), owner)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, out)
}

// channel reads the caller's provider with key; the deployment's channels
// are not among them. ok is false once the old 404 or a 500 is written.
func (d *deps) channel(w http.ResponseWriter, r *http.Request, owner kernel.OwnerID, key string) (modelapp.ChannelView, bool) {
	c, err := d.settings.ChannelByKey(r.Context(), owner, key)
	switch {
	case errors.Is(err, modelapp.ErrNotFound):
		fail(w, http.StatusNotFound, "provider not found")
		return c, false
	case err != nil:
		d.internal(w, r, err)
		return c, false
	}
	return c, true
}
