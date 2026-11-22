package httpapi

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// handlerFunc returns the status and body of a success; a nil body is an
// empty response.
type handlerFunc func(r *http.Request, c caller) (int, any, error)

func handle(scope scopeFunc, fn handlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := scope(r.Context())
		if err != nil {
			writeError(w, err)
			return
		}
		status, body, err := fn(r, c)
		if err != nil {
			writeError(w, err)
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
	svc    *app.Channels
	remote *app.Probe
	scope  scopeFunc
}

func (h channelRoutes) register(mux *http.ServeMux, base string) {
	mux.Handle("GET "+base, handle(h.scope, h.list))
	mux.Handle("POST "+base, handle(h.scope, h.create))
	mux.Handle("PATCH "+base+"/{id}", handle(h.scope, h.update))
	mux.Handle("PUT "+base+"/{id}/key", handle(h.scope, h.rotateKey))
	mux.Handle("PUT "+base+"/{id}/enabled", handle(h.scope, h.setEnabled))
	mux.Handle("DELETE "+base+"/{id}", handle(h.scope, h.delete))
	mux.Handle("GET "+base+"/{id}/remote-models", handle(h.scope, h.remoteModels))
}

func channelID(r *http.Request) domain.ChannelID { return domain.ChannelID(r.PathValue("id")) }

func (h channelRoutes) list(r *http.Request, c caller) (int, any, error) {
	vs, err := h.svc.List(r.Context(), c.scope)
	if err != nil {
		return 0, nil, err
	}
	out := make([]channelJSON, len(vs))
	for i, v := range vs {
		out[i] = channelOf(v)
	}
	return http.StatusOK, out, nil
}

type createChannelJSON struct {
	Name          string                   `json:"name"`
	BaseURL       string                   `json:"base_url"`
	Format        domain.Format            `json:"format"`
	Params        domain.DialectParams     `json:"params"`
	Location      locationJSON             `json:"location"`
	Key           keyJSON                  `json:"key"`
	RoutingPolicy *domain.RoutingOverrides `json:"routing_policy,omitempty"`
}

func (h channelRoutes) create(r *http.Request, c caller) (int, any, error) {
	var in createChannelJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	cmd := app.CreateChannelInput{Scope: c.scope, Name: in.Name, BaseURL: in.BaseURL,
		Format: in.Format, Params: in.Params, Location: in.Location.domain(), Key: in.Key.app()}
	if in.RoutingPolicy != nil {
		cmd.RoutingOverrides = *in.RoutingPolicy
	}
	v, err := h.svc.Create(r.Context(), cmd)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, channelOf(v), nil
}

type endpointJSON struct {
	BaseURL string               `json:"base_url"`
	Format  domain.Format        `json:"format"`
	Params  domain.DialectParams `json:"params"`
}

type updateChannelJSON struct {
	Version       int                      `json:"version"`
	Endpoint      *endpointJSON            `json:"endpoint"`
	Location      *locationJSON            `json:"location"`
	RoutingPolicy *domain.RoutingOverrides `json:"routing_policy,omitempty"`
}

func (h channelRoutes) update(r *http.Request, c caller) (int, any, error) {
	var in updateChannelJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	u := app.UpdateChannelInput{Scope: c.scope, ID: channelID(r), Version: in.Version, RoutingOverrides: in.RoutingPolicy}
	if e := in.Endpoint; e != nil {
		u.Endpoint = &app.Endpoint{BaseURL: e.BaseURL, Format: e.Format, Params: e.Params}
	}
	if in.Location != nil {
		l := in.Location.domain()
		u.Location = &l
	}
	v, err := h.svc.Update(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, channelOf(v), nil
}
