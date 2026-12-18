package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
	usageapp "github.com/mochyai/mochy/internal/usage/app"
)

// handlerFunc returns the status and body of a success; a nil body is an
// empty response.
type handlerFunc func(r *http.Request, c caller) (int, any, error)

func handle(scope scopeFunc, log *slog.Logger, fn handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := scope(r.Context())
		if err != nil {
			writeError(w, r, log, err)
			return
		}
		status, body, err := fn(r, c)
		if err != nil {
			writeError(w, r, log, err)
			return
		}
		if body == nil {
			w.WriteHeader(status)
			return
		}
		writeJSON(w, status, body)
	}
}

// versionQuery reads the required ?version= of a DELETE.
func versionQuery(r *http.Request) (int, error) {
	v, err := strconv.Atoi(r.URL.Query().Get("version"))
	if err != nil {
		return 0, fmt.Errorf("%w: version query parameter required", errBadRequest)
	}
	return v, nil
}

type channelRoutes struct {
	svc      *app.Channels
	catalog  *app.Catalog
	settings *app.Settings
	balance  *usageapp.Balance
	remote   *app.Probe
	scope    scopeFunc
	user     bool
	log      *slog.Logger
}

func (h channelRoutes) register(mux *http.ServeMux, base string) {
	mux.Handle("GET "+base, handle(h.scope, h.log, h.list))
	mux.Handle("POST "+base, handle(h.scope, h.log, h.create))
	mux.Handle("PATCH "+base+"/{id}", handle(h.scope, h.log, h.update))
	mux.Handle("PUT "+base+"/{id}/key", handle(h.scope, h.log, h.rotateKey))
	mux.Handle("PUT "+base+"/{id}/enabled", handle(h.scope, h.log, h.setEnabled))
	mux.Handle("DELETE "+base+"/{id}", handle(h.scope, h.log, h.delete))
	mux.Handle("POST "+base+"/{id}/unlinked", handle(h.scope, h.log, h.addUnlinked))
	mux.Handle("PUT "+base+"/{id}/unlinked", handle(h.scope, h.log, h.setUnlinkedFormats))
	mux.Handle("DELETE "+base+"/{id}/unlinked", handle(h.scope, h.log, h.removeUnlinked))
	if h.remote != nil {
		mux.Handle("GET "+base+"/{id}/remote-models", handle(h.scope, h.log, h.remoteModels))
		mux.Handle("GET "+base+"/{id}/balance", handle(h.scope, h.log, h.channelBalance))
	}
	if h.user {
		mux.HandleFunc("GET "+base+"/presets", h.presets)
		if h.settings != nil {
			mux.Handle("PUT "+base+"/{id}/binding", handle(h.scope, h.log, h.replaceBinding))
			mux.Handle("GET "+base+"/official", handle(h.scope, h.log, h.official))
			mux.Handle("POST "+base+"/reorder", handle(h.scope, h.log, h.reorder))
			mux.Handle("POST "+base+"/reset", handle(h.scope, h.log, h.reset))
		}
	}
}

func channelID(r *http.Request) domain.ChannelID { return domain.ChannelID(r.PathValue("id")) }

func (h channelRoutes) bindingsByChannel(ctx context.Context, c caller) (map[domain.ChannelID][]channelBindingJSON, error) {
	out := map[domain.ChannelID][]channelBindingJSON{}
	if !h.user || h.catalog == nil {
		return out, nil
	}
	models, err := h.catalog.List(ctx, c.owner)
	if err != nil {
		return nil, err
	}
	for _, v := range models {
		if v.Scope != c.scope {
			continue
		}
		for _, b := range v.Bindings {
			fs := b.Formats.Formats()
			if fs == nil {
				fs = []domain.Format{}
			}
			out[b.Channel] = append(out[b.Channel], channelBindingJSON{
				Model: v.ID, ModelKey: v.Key, Upstream: b.Upstream, Formats: fs,
			})
		}
	}
	return out, nil
}

func (h channelRoutes) listChannels(ctx context.Context, c caller) ([]channelJSON, error) {
	vs, err := h.svc.List(ctx, c.scope)
	if err != nil {
		return nil, err
	}
	if !h.user || h.settings == nil {
		out := make([]channelJSON, len(vs))
		for i, v := range vs {
			out[i] = channelWithMeta(v, i, nil)
		}
		return out, nil
	}
	order, err := h.settings.ChannelOrder(ctx, c.owner)
	if err != nil {
		return nil, err
	}
	binds, err := h.bindingsByChannel(ctx, c)
	if err != nil {
		return nil, err
	}
	return placeChannels(vs, order, binds), nil
}

func placeChannels(vs []app.ChannelView, order []string, binds map[domain.ChannelID][]channelBindingJSON) []channelJSON {
	byKey := make(map[string]app.ChannelView, len(vs))
	for _, v := range vs {
		byKey[v.Key] = v
	}
	out := make([]channelJSON, 0, len(vs))
	seen := make(map[string]bool, len(vs))
	for i, key := range order {
		if v, ok := byKey[key]; ok {
			out = append(out, channelWithMeta(v, i, binds[v.ID]))
			seen[key] = true
		}
	}
	nextPos := len(order)
	for _, v := range vs {
		if !seen[v.Key] {
			out = append(out, channelWithMeta(v, nextPos, binds[v.ID]))
			nextPos++
		}
	}
	return out
}

func (h channelRoutes) enrichChannel(ctx context.Context, c caller, v app.ChannelView) (channelJSON, error) {
	if !h.user || h.settings == nil {
		return channelOf(v), nil
	}
	order, err := h.settings.ChannelOrder(ctx, c.owner)
	if err != nil {
		return channelJSON{}, err
	}
	binds, err := h.bindingsByChannel(ctx, c)
	if err != nil {
		return channelJSON{}, err
	}
	pos := len(order)
	for i, key := range order {
		if key == v.Key {
			pos = i
			break
		}
	}
	return channelWithMeta(v, pos, binds[v.ID]), nil
}

func (h channelRoutes) list(r *http.Request, c caller) (int, any, error) {
	out, err := h.listChannels(r.Context(), c)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}

type createChannelJSON struct {
	ClientKey      string                             `json:"client_key"`
	Name           string                             `json:"name"`
	BaseURL        string                             `json:"base_url"`
	Format         domain.Format                      `json:"format"`
	Formats        []domain.Format                    `json:"formats"`
	Endpoints      map[domain.Format]endpointSpecJSON `json:"endpoints"`
	Params         domain.DialectParams               `json:"params"`
	Location       locationJSON                       `json:"location"`
	Key            keyJSON                            `json:"key"`
	NoKey          bool                               `json:"no_key"`
	InlineImages   bool                               `json:"inline_images"`
	Enabled        *bool                              `json:"enabled"`
	RoutingPolicy  *domain.RoutingOverrides           `json:"routing_policy,omitempty"`
	BalanceAdapter string                             `json:"balance_adapter,omitempty"`
}

func (h channelRoutes) create(r *http.Request, c caller) (int, any, error) {
	var in createChannelJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	if in.ClientKey != "" && h.user && h.settings != nil && h.settings.Reserved(in.ClientKey) {
		return 0, nil, errReservedKey
	}
	format := in.Format
	var formats []domain.Format
	if in.Formats != nil {
		formats = normalizeFormats(in.Formats)
		if format == "" {
			format = primaryFormat(formats)
		}
	}
	disabled := in.Enabled != nil && !*in.Enabled
	cmd := app.CreateChannelInput{
		Scope: c.scope, Name: in.Name, BaseURL: in.BaseURL,
		Format: format, Params: in.Params, Location: in.Location.domain(), Key: in.Key.app(),
		ClientKey: in.ClientKey, Formats: formats, InlineImages: in.InlineImages,
		NoKey: in.NoKey, Disabled: disabled, Endpoints: endpointsIn(in.Endpoints),
		BalanceAdapter: in.BalanceAdapter,
	}
	if in.RoutingPolicy != nil {
		cmd.RoutingOverrides = *in.RoutingPolicy
	}
	v, err := h.svc.Create(r.Context(), cmd)
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, out, nil
}

type endpointJSON struct {
	BaseURL string               `json:"base_url"`
	Format  domain.Format        `json:"format"`
	Params  domain.DialectParams `json:"params"`
}

type updateChannelJSON struct {
	Version       int                      `json:"version"`
	Name          *string                  `json:"name"`
	Endpoint      *endpointJSON            `json:"endpoint"`
	Location      *locationJSON            `json:"location"`
	Formats       []domain.Format          `json:"formats"`
	Endpoints     json.RawMessage          `json:"endpoints"`
	InlineImages  *bool                    `json:"inline_images"`
	Enabled       *bool                    `json:"enabled"`
	Key           *keyJSON                 `json:"key"`
	ClearKey      bool                     `json:"clear_key"`
	RoutingPolicy *domain.RoutingOverrides `json:"routing_policy,omitempty"`
}

func (h channelRoutes) update(r *http.Request, c caller) (int, any, error) {
	var in updateChannelJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	eps, err := endpointsField(in.Endpoints)
	if err != nil {
		return 0, nil, err
	}
	u := app.UpdateChannelInput{
		Scope: c.scope, ID: channelID(r), Version: in.Version, Name: in.Name,
		InlineImages: in.InlineImages, Enabled: in.Enabled, Endpoints: eps, ClearKey: in.ClearKey,
		RoutingOverrides: in.RoutingPolicy,
	}
	if in.Formats != nil {
		if len(in.Formats) == 0 {
			u.Formats = []domain.Format{domain.FormatOpenAI}
			empty := domain.Endpoints{}
			u.Endpoints = &empty
		} else {
			u.Formats = normalizeFormats(in.Formats)
		}
	}
	if e := in.Endpoint; e != nil {
		u.Endpoint = &app.Endpoint{BaseURL: e.BaseURL, Format: e.Format, Params: e.Params}
	}
	if in.Location != nil {
		l := in.Location.domain()
		u.Location = &l
	}
	if in.Key != nil {
		k := in.Key.app()
		u.Key = &k
	}
	v, err := h.svc.Update(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}
