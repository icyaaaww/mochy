package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// The old known-channel routes (main #161, old
// internal/api/provider_probe_handler.go): the channel list, and reading a
// channel's model list, key and balance through model/app.Probe.

// maxProbeBody bounds a probe request: a channel's address, formats,
// endpoints and key.
const maxProbeBody = 64 << 10

// channelPresetOut is a known channel as the client sees it: what a new channel
// copies and what it offers, without its headers or verified_at.
type channelPresetOut struct {
	ID          string                           `json:"id"`
	Name        string                           `json:"name"`
	Group       string                           `json:"group"`
	Match       []string                         `json:"match"`
	BaseURL     string                           `json:"base_url"`
	Formats     []string                         `json:"formats"`
	Endpoints   map[string]domain.PresetEndpoint `json:"endpoints"` // {} when every format follows base_url
	ModelList   string                           `json:"model_list"`
	Check       string                           `json:"check,omitempty"`
	Balance     string                           `json:"balance,omitempty"`
	Currency    string                           `json:"currency,omitempty"`
	KeyPrefixes []string                         `json:"key_prefixes,omitempty"`
	KeyHints    []domain.PresetKeyHint           `json:"key_hints,omitempty"`
	Links       domain.PresetLinks               `json:"links"`
}

func (d *deps) listChannelPresets(w http.ResponseWriter, _ *http.Request) {
	ps := domain.Presets()
	out := make([]channelPresetOut, len(ps))
	for i, p := range ps {
		eps := p.Endpoints
		if eps == nil {
			eps = map[string]domain.PresetEndpoint{}
		}
		out[i] = channelPresetOut{ID: p.ID, Name: p.Name, Group: p.Group, Match: p.Match, BaseURL: p.BaseURL,
			Formats: p.Formats, Endpoints: eps, ModelList: p.ModelList, Check: p.Check, Balance: p.Balance,
			Currency: p.Currency, KeyPrefixes: p.KeyPrefixes, KeyHints: p.KeyHints, Links: p.Links}
	}
	// The list changes only with a release.
	w.Header().Set("Cache-Control", "private, max-age=3600")
	kit.JSON(w, http.StatusOK, out)
}

// presetID is the known channel at baseURL, "" for none; worked out, never
// stored.
func presetID(baseURL string) string {
	p, _ := domain.MatchPreset(baseURL)
	return p.ID
}

// probeBody is the body of POST /providers/probe: a saved channel (its
// stored key unless api_key is given), or a draft. The executor ids name
// the browser tab of a client-mode channel; the browser executor is not
// linked yet (MP-45), so they are read and not used.
type probeBody struct {
	ProviderID       string                  `json:"provider_id,omitempty"`
	BaseURL          string                  `json:"base_url,omitempty"`
	Formats          []string                `json:"formats,omitempty"`
	Endpoints        map[string]endpointJSON `json:"endpoints,omitempty"`
	APIKey           string                  `json:"api_key,omitempty"`
	ExecutionMode    string                  `json:"execution_mode,omitempty"`
	MachineID        string                  `json:"machine_id,omitempty"`
	ClientExecutorID string                  `json:"client_executor_id,omitempty"`
	ClientInstanceID string                  `json:"client_instance_id,omitempty"`
}

func (d *deps) probeChannel(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var b probeBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProbeBody)).Decode(&b); err != nil {
		fail(w, http.StatusBadRequest, "invalid request body")
		return
	}
	t := modelapp.ProbeTarget{Scope: domain.OwnerScope(owner), Key: kernel.NewSecret(strings.TrimSpace(b.APIKey))}
	if b.ProviderID != "" {
		c, ok := d.channel(w, r, owner, b.ProviderID)
		if !ok {
			return
		}
		t.Channel = c.ID
	} else if t.Draft, ok = probeDraft(w, b, t.Key); !ok {
		return
	}
	res, err := d.probe.Probe(r.Context(), owner, t)
	switch {
	case err == nil:
		kit.JSON(w, http.StatusOK, probeOut(res))
	case t.Draft != nil:
		d.channelErr(w, r, err)
	default:
		d.probeErr(w, r, err)
	}
}

// probeDraft checks a draft as creating a channel would, before it is
// read: its address, then its execution mode. Its formats and endpoints are
// checked by the channel rules in model/app; ok is false once the answer is
// written.
func probeDraft(w http.ResponseWriter, b probeBody, key kernel.Secret) (*modelapp.ProbeDraft, bool) {
	if strings.TrimSpace(b.BaseURL) == "" {
		fail(w, http.StatusBadRequest, "provider_id or base_url is required")
		return nil, false
	}
	if !validURL(w, b.BaseURL) {
		return nil, false
	}
	if b.ExecutionMode == modeClient {
		// No browser executor to read the draft through.
		failCode(w, http.StatusUnprocessableEntity, "CLIENT_EXECUTOR_DISABLED", "client executor is disabled")
		return nil, false
	}
	loc, ok := location(w, b.ExecutionMode, b.MachineID)
	if !ok {
		return nil, false
	}
	if loc.Unbound() {
		// A draft is read from where it sends; without a computer, nowhere.
		fail(w, http.StatusBadRequest, "machine_id is required in machine execution mode")
		return nil, false
	}
	return &modelapp.ProbeDraft{BaseURL: b.BaseURL, Formats: providerFormats(b.Formats),
		Endpoints: endpointsIn(b.Endpoints), Location: loc, Key: key}, true
}

// balance reads a saved channel's balance with its stored key.
func (d *deps) balance(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	c, ok := d.channel(w, r, owner, r.PathValue("id"))
	if !ok {
		return
	}
	b, err := d.probe.Balance(r.Context(), owner, modelapp.ProbeTarget{Scope: domain.OwnerScope(owner), Channel: c.ID})
	if err != nil {
		d.probeErr(w, r, err)
		return
	}
	kit.JSON(w, http.StatusOK, balanceOut(*b))
}

// probeErr answers a read of a saved channel that could not be made: the
// channel or its balance is not there, or the upstream failed (its kind,
// never its text).
func (d *deps) probeErr(w http.ResponseWriter, r *http.Request, err error) {
	var pe *domain.ProbeError
	switch {
	case errors.Is(err, modelapp.ErrNotFound):
		fail(w, http.StatusNotFound, "provider not found")
	case errors.Is(err, domain.ErrNoBalance):
		fail(w, http.StatusNotFound, "channel reports no balance")
	case errors.As(err, &pe):
		kit.JSON(w, http.StatusBadGateway, map[string]any{"error": "upstream balance unavailable", "kind": pe.Kind, "status": pe.Status})
	default:
		d.log.ErrorContext(r.Context(), "compat/models: channel read failed", "path", r.URL.Path, "err", err)
		fail(w, http.StatusInternalServerError, "channel read failed")
	}
}

// The old biz.ProbeResult, ChannelModel, ChannelBalance and ProbeError
// shapes.
type (
	probeErrOut struct {
		Kind   domain.ProbeKind `json:"kind"`
		Status int              `json:"status,omitempty"`
	}
	channelModelOut struct {
		ID            string   `json:"id"`
		Name          string   `json:"name,omitempty"`
		ContextWindow int      `json:"context_window,omitempty"`
		MaxOutput     int      `json:"max_output,omitempty"`
		PriceIn       *float64 `json:"price_in,omitempty"`
		PriceOut      *float64 `json:"price_out,omitempty"`
		PriceCurrency string   `json:"price_currency,omitempty"`
		Free          bool     `json:"free,omitempty"`
	}
	balanceJSON struct {
		Kind             domain.BalanceKind `json:"kind"`
		Amount           string             `json:"amount"`
		Currency         string             `json:"currency"`
		Limit            *float64           `json:"limit,omitempty"`
		UsedMonth        *float64           `json:"used_month,omitempty"`
		FreeRequestsLeft *int               `json:"free_requests_left,omitempty"`
		Low              bool               `json:"low,omitempty"`
	}
	probeResultOut struct {
		Auth        domain.ProbeAuthResult `json:"auth"`
		Error       *probeErrOut           `json:"error,omitempty"`
		Models      []channelModelOut      `json:"models"`
		ModelsError *probeErrOut           `json:"models_error,omitempty"`
		Balance     *balanceJSON           `json:"balance,omitempty"`
	}
)

func probeOut(r domain.ProbeResult) probeResultOut {
	out := probeResultOut{Auth: r.Auth, Error: probeErrOf(r.Error), ModelsError: probeErrOf(r.ModelsError),
		Models: make([]channelModelOut, len(r.Models))}
	for i, m := range r.Models {
		out.Models[i] = channelModelOut{ID: m.ID, Name: m.Name, ContextWindow: m.ContextWindow, MaxOutput: m.MaxOutput,
			PriceIn: m.PriceIn, PriceOut: m.PriceOut, PriceCurrency: m.PriceCurrency, Free: m.Free}
	}
	if r.Balance != nil {
		b := balanceOut(*r.Balance)
		out.Balance = &b
	}
	return out
}

func probeErrOf(e *domain.ProbeError) *probeErrOut {
	if e == nil {
		return nil
	}
	return &probeErrOut{Kind: e.Kind, Status: e.Status}
}

func balanceOut(b domain.ChannelBalance) balanceJSON {
	return balanceJSON{Kind: b.Kind, Amount: b.Amount, Currency: b.Currency, Limit: b.Limit, UsedMonth: b.UsedMonth,
		FreeRequestsLeft: b.FreeRequestsLeft, Low: b.Low}
}
