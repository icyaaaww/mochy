package httpapi

import (
	"net/http"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type catalogRoutes struct {
	svc   *app.Catalog
	scope scopeFunc
}

func (h catalogRoutes) register(mux *http.ServeMux, base string) {
	mux.Handle("POST "+base, handle(h.scope, h.create))
	mux.Handle("PUT "+base+"/{id}/capabilities", handle(h.scope, h.setCaps))
	mux.Handle("POST "+base+"/{id}/bind", handle(h.scope, h.bind))
	mux.Handle("POST "+base+"/{id}/unbind", handle(h.scope, h.unbind))
	mux.Handle("POST "+base+"/{id}/reorder", handle(h.scope, h.reorder))
	mux.Handle("DELETE "+base+"/{id}", handle(h.scope, h.delete))
}

func modelID(r *http.Request) domain.ModelID { return domain.ModelID(r.PathValue("id")) }

// modelResult answers a catalog command.
func modelResult(status int, v app.ModelView, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return status, modelOf(v), nil
}

type createModelJSON struct {
	Name string   `json:"name"`
	Caps capsJSON `json:"capabilities"`
}

func (h catalogRoutes) create(r *http.Request, c caller) (int, any, error) {
	var in createModelJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.Create(r.Context(), c.scope, in.Name, in.Caps.domain())
	return modelResult(http.StatusCreated, v, err)
}

type setCapsJSON struct {
	Version int      `json:"version"`
	Caps    capsJSON `json:"capabilities"`
}

func (h catalogRoutes) setCaps(r *http.Request, c caller) (int, any, error) {
	var in setCapsJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.UpdateCapabilities(r.Context(), c.scope, modelID(r), in.Version, in.Caps.domain())
	return modelResult(http.StatusOK, v, err)
}

type bindJSON struct {
	Version  int              `json:"version"`
	Channel  domain.ChannelID `json:"channel"`
	Upstream string           `json:"upstream"`
}

func (h catalogRoutes) bind(r *http.Request, c caller) (int, any, error) {
	var in bindJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.BindChannel(r.Context(), c.scope, modelID(r), in.Version, in.Channel, in.Upstream)
	return modelResult(http.StatusOK, v, err)
}

type unbindJSON struct {
	Version int              `json:"version"`
	Channel domain.ChannelID `json:"channel"`
}

func (h catalogRoutes) unbind(r *http.Request, c caller) (int, any, error) {
	var in unbindJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.UnbindChannel(r.Context(), c.scope, modelID(r), in.Version, in.Channel)
	return modelResult(http.StatusOK, v, err)
}

type reorderJSON struct {
	Version int                `json:"version"`
	Order   []domain.ChannelID `json:"order"`
}

func (h catalogRoutes) reorder(r *http.Request, c caller) (int, any, error) {
	var in reorderJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.ReorderBindings(r.Context(), c.scope, modelID(r), in.Version, in.Order)
	return modelResult(http.StatusOK, v, err)
}

func (h catalogRoutes) delete(r *http.Request, c caller) (int, any, error) {
	version, err := versionQuery(r)
	if err != nil {
		return 0, nil, err
	}
	if err := h.svc.Delete(r.Context(), c.scope, modelID(r), version); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, nil
}
