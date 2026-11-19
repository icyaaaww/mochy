package httpapi

import (
	"net/http"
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
	return http.StatusOK, channelOf(v), nil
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
	return http.StatusOK, channelOf(v), nil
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
