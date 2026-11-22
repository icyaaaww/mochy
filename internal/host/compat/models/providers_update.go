package models

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type updateProviderBody struct {
	Name          *string `json:"name"`
	Enabled       *bool   `json:"enabled"`
	ExecutionMode *string `json:"execution_mode"`
	MachineID     *string `json:"machine_id"`
	InlineImages  *bool   `json:"inline_images"`
	BaseURL       *string `json:"base_url"`
	APIKey        *string `json:"api_key"`
	// Absent keeps the formats; [] is the default openai and clears the
	// endpoints, as the old handler cleared both.
	SupportedFormats []string `json:"supported_formats"`
	// Endpoints absent or null keeps them, {} clears, a map replaces; with
	// formats changed alone, those of formats no longer listed go.
	Endpoints json.RawMessage `json:"endpoints"`
	// RoutingPolicy absent or null keeps overrides, {} clears, an object replaces.
	RoutingPolicy json.RawMessage `json:"routing_policy"`
}

// updateProvider changes only the fields the body names; "api_key": ""
// clears the key and an omitted one keeps it (model row 71). Only a change
// of mode or machine is checked against the machine (model row 32).
func (d *deps) updateProvider(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	c, ok := d.channel(w, r, owner, r.PathValue("id"))
	if !ok {
		return
	}
	var b updateProviderBody
	if !decode(w, r, &b) {
		return
	}
	endpoints, ok := endpointsField(w, b.Endpoints)
	if !ok {
		return
	}
	rp, ok := routingPolicyField(w, b.RoutingPolicy)
	if !ok {
		return
	}
	var loc *domain.Location
	if b.ExecutionMode != nil || b.MachineID != nil {
		mode, machine := modeOf(c.Location.Kind), string(c.Location.Machine)
		if b.ExecutionMode != nil {
			mode = *b.ExecutionMode
		}
		if b.MachineID != nil {
			machine = *b.MachineID
		}
		if mode != modeMachine {
			machine = ""
		}
		l, ok := location(w, mode, machine)
		if !ok {
			return
		}
		loc = &l
	}
	if b.BaseURL != nil && !validURL(w, *b.BaseURL) {
		return
	}
	now := d.channelNow(r.Context(), owner, c.Key)
	err := lastWins(c, now, func(c modelapp.ChannelView) error {
		in := modelapp.UpdateChannelInput{Scope: c.Scope, ID: c.ID, Version: c.Version, Name: b.Name,
			InlineImages: b.InlineImages, Endpoints: endpoints, RoutingOverrides: rp, Location: loc, Enabled: b.Enabled}
		in.Formats, in.Endpoints = formatsUpdate(b.SupportedFormats, endpoints)
		if b.BaseURL != nil {
			in.Endpoint = &modelapp.Endpoint{BaseURL: *b.BaseURL, Format: c.Format, Params: c.Params}
		}
		if b.APIKey != nil {
			if *b.APIKey == "" {
				in.ClearKey = true
			} else {
				k := modelapp.Key{Plain: kernel.NewSecret(*b.APIKey)}
				in.Key = &k
			}
		}
		_, err := d.channels.Update(r.Context(), in)
		return err
	})
	if err != nil {
		d.channelErr(w, r, err)
		return
	}
	d.providerWritten(w, r, owner, http.StatusOK, c.Key)
}

// deleteProvider deletes the channel; its bindings and order go with it.
func (d *deps) deleteProvider(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	c, ok := d.channel(w, r, owner, r.PathValue("id"))
	if !ok {
		return
	}
	err := lastWins(c, d.channelNow(r.Context(), owner, c.Key), func(c modelapp.ChannelView) error {
		return d.channels.Delete(r.Context(), c.Scope, c.ID, c.Version)
	})
	switch {
	case errors.Is(err, modelapp.ErrNotFound):
		fail(w, http.StatusNotFound, "provider not found")
	case err != nil:
		d.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// reorderProviders sets the global channel order: the old client lists
// every channel, the deployment's it places among the own ones; one it
// leaves out is unplaced and goes after them.
func (d *deps) reorderProviders(w http.ResponseWriter, r *http.Request) {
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
	err := d.settings.ReorderChannels(r.Context(), owner, body.IDs)
	switch {
	case errors.Is(err, modelapp.ErrInvalid):
		fail(w, http.StatusBadRequest, "ids do not match existing providers")
	case err != nil:
		d.internal(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (d *deps) resetProviders(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	if err := d.settings.ResetChannels(r.Context(), owner); err != nil {
		d.internal(w, r, err)
		return
	}
	d.listProviders(w, r)
}
