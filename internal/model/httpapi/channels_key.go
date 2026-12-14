package httpapi

import (
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type rotateKeyJSON struct {
	Version int     `json:"version"`
	Key     keyJSON `json:"key"`
}

func (h channelRoutes) rotateKey(r *http.Request, c caller) (int, any, error) {
	var in rotateKeyJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.RotateKey(r.Context(), c.scope, channelID(r), in.Version, in.Key.app())
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}

type enabledJSON struct {
	Version int  `json:"version"`
	Enabled bool `json:"enabled"`
}

func (h channelRoutes) setEnabled(r *http.Request, c caller) (int, any, error) {
	var in enabledJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := h.svc.SetEnabled(r.Context(), c.scope, channelID(r), in.Version, in.Enabled)
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}

func (h channelRoutes) delete(r *http.Request, c caller) (int, any, error) {
	version, err := versionQuery(r)
	if err != nil {
		return 0, nil, err
	}
	if err := h.svc.Delete(r.Context(), c.scope, channelID(r), version); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, nil
}

// remoteModelJSON is one upstream model; prices are per million tokens.
type remoteModelJSON struct {
	Match         *string  `json:"match,omitempty"`
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	ContextWindow int      `json:"context_window,omitempty"`
	MaxOutput     int      `json:"max_output,omitempty"`
	PriceIn       *float64 `json:"price_in,omitempty"`
	PriceOut      *float64 `json:"price_out,omitempty"`
	PriceCurrency string   `json:"price_currency,omitempty"`
	Free          bool     `json:"free,omitempty"`
}

// remoteModels lists the upstream models of a saved channel, from where
// its requests are sent; a list the upstream refused is 502.
func (h channelRoutes) remoteModels(r *http.Request, c caller) (int, any, error) {
	ms, err := h.remote.Models(r.Context(), c.owner, c.scope, channelID(r))
	if err != nil {
		return 0, nil, err
	}
	out := make([]remoteModelJSON, len(ms))
	for i, m := range ms {
		out[i] = remoteModelJSON{ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow, MaxOutput: m.MaxOutput,
			PriceIn: m.PriceIn, PriceOut: m.PriceOut, PriceCurrency: m.PriceCurrency, Free: m.Free}
	}
	return http.StatusOK, out, nil
}

type bindingSideJSON struct {
	Model    domain.ModelID `json:"model"`
	Upstream string         `json:"upstream"`
	Version  int            `json:"version"`
}

func (h channelRoutes) replaceBinding(r *http.Request, c caller) (int, any, error) {
	var in struct {
		From    bindingSideJSON `json:"from"`
		To      bindingSideJSON `json:"to"`
		Formats []domain.Format `json:"formats"`
	}
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	formats, err := domain.NewFormatSet(in.Formats)
	if err != nil {
		return 0, nil, err
	}
	edit := app.BindingEdit{Channel: channelID(r), From: app.BindingSide(in.From), To: app.BindingSide(in.To), Formats: formats}
	if err := h.settings.ReplaceBinding(r.Context(), c.owner, edit); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]int{"from_version": in.From.Version + 1, "to_version": in.To.Version + 1}, nil
}

type unlinkedMutationJSON struct {
	Version  int             `json:"version"`
	Upstream string          `json:"upstream"`
	Formats  []domain.Format `json:"formats"`
}

func (h channelRoutes) addUnlinked(r *http.Request, c caller) (int, any, error) {
	var in unlinkedMutationJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	set, err := domain.NewFormatSet(in.Formats)
	if err != nil {
		return 0, nil, err
	}
	v, err := h.svc.AddUnlinked(r.Context(), c.scope, channelID(r), in.Version, domain.UnlinkedBinding{
		Upstream: in.Upstream, Formats: set,
	})
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, out, nil
}

func (h channelRoutes) setUnlinkedFormats(r *http.Request, c caller) (int, any, error) {
	var in unlinkedMutationJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	set, err := domain.NewFormatSet(in.Formats)
	if err != nil {
		return 0, nil, err
	}
	v, err := h.svc.SetUnlinkedFormats(r.Context(), c.scope, channelID(r), in.Version, in.Upstream, set)
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}

func (h channelRoutes) removeUnlinked(r *http.Request, c caller) (int, any, error) {
	version, err := versionQuery(r)
	if err != nil {
		return 0, nil, err
	}
	upstream := r.URL.Query().Get("upstream")
	if upstream == "" {
		return 0, nil, fmt.Errorf("%w: upstream query parameter required", errBadRequest)
	}
	v, err := h.svc.RemoveUnlinked(r.Context(), c.scope, channelID(r), version, upstream)
	if err != nil {
		return 0, nil, err
	}
	out, err := h.enrichChannel(r.Context(), c, v)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}
