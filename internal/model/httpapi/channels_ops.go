package httpapi

import (
	"fmt"
	"net/http"

	"github.com/mochyai/mochy/internal/model/domain"
	usagedomain "github.com/mochyai/mochy/internal/usage/domain"
)

type officialChannelJSON struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Label    string   `json:"label"`
	Models   []string `json:"models"`
	Balance  *float64 `json:"balance"`
	Position *int     `json:"position"`
}

func (h channelRoutes) official(r *http.Request, c caller) (int, any, error) {
	cs, err := h.settings.OfficialChannels(r.Context(), c.owner)
	if err != nil {
		return 0, nil, err
	}
	out := make([]officialChannelJSON, len(cs))
	for i, ch := range cs {
		models := ch.Models
		if models == nil {
			models = []string{}
		}
		out[i] = officialChannelJSON{ID: ch.Key, Name: ch.Name, Label: ch.Label, Models: models, Position: ch.Position}
		if ch.Grant != nil {
			if h.balance == nil {
				return 0, nil, fmt.Errorf("model: balance service not configured for %s", ch.Key)
			}
			micro, err := h.balance.Do(r.Context(), c.owner, ch.Key, *ch.Grant)
			if err != nil {
				return 0, nil, fmt.Errorf("balance on %s: %w", ch.Key, err)
			}
			b := usagedomain.Credits(micro)
			out[i].Balance = &b
		}
	}
	return http.StatusOK, map[string][]officialChannelJSON{"channels": out}, nil
}

type channelPresetJSON struct {
	ID          string                             `json:"id"`
	Name        string                             `json:"name"`
	Group       string                             `json:"group"`
	Match       []string                           `json:"match"`
	BaseURL     string                             `json:"base_url"`
	Formats     []domain.Format                    `json:"formats"`
	Endpoints   map[domain.Format]endpointSpecJSON `json:"endpoints"`
	ModelList   string                             `json:"model_list"`
	Check       string                             `json:"check,omitempty"`
	Balance     string                             `json:"balance,omitempty"`
	Currency    string                             `json:"currency,omitempty"`
	KeyPrefixes []string                           `json:"key_prefixes,omitempty"`
	KeyHints    []domain.PresetKeyHint             `json:"key_hints,omitempty"`
	Links       domain.PresetLinks                 `json:"links"`
}

func (h channelRoutes) presets(w http.ResponseWriter, r *http.Request) {
	if _, err := h.scope(r.Context()); err != nil {
		writeError(w, r, h.log, err)
		return
	}
	ps := domain.Presets()
	out := make([]channelPresetJSON, 0, len(ps))
	for _, p := range ps {
		fs, err := p.ChannelFormats()
		if err != nil {
			writeError(w, r, h.log, err)
			return
		}
		out = append(out, channelPresetJSON{
			ID: p.ID, Name: p.Name, Group: p.Group, Match: p.Match, BaseURL: p.BaseURL,
			Formats: fs, Endpoints: endpointsOut(p.ChannelEndpoints()),
			ModelList: p.ModelList, Check: p.Check, Balance: p.Balance, Currency: p.Currency,
			KeyPrefixes: p.KeyPrefixes, KeyHints: p.KeyHints, Links: p.Links,
		})
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	writeJSON(w, http.StatusOK, out)
}

func (h channelRoutes) reorder(r *http.Request, c caller) (int, any, error) {
	var in idsReorderJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	if err := h.settings.ReorderChannels(r.Context(), c.owner, in.IDs); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, nil
}

func (h channelRoutes) reset(r *http.Request, c caller) (int, any, error) {
	if err := h.settings.ResetChannels(r.Context(), c.owner); err != nil {
		return 0, nil, err
	}
	out, err := h.listChannels(r.Context(), c)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, out, nil
}
