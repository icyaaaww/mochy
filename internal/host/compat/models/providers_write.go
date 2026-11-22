package models

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type createProviderBody struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Enabled          *bool    `json:"enabled"`
	ExecutionMode    string   `json:"execution_mode"`
	MachineID        string   `json:"machine_id"`
	InlineImages     bool     `json:"inline_images"`
	BaseURL          string   `json:"base_url"`
	APIKey           *string  `json:"api_key"`
	SupportedFormats []string `json:"supported_formats"`
	// Endpoints are stored as given (main #157).
	Endpoints     map[string]endpointJSON `json:"endpoints"`
	RoutingPolicy json.RawMessage         `json:"routing_policy"`
}

// location validates an old execution mode and machine into a channel
// location; ok is false once the old 400 is written. Only server, client
// and machine are modes. A client channel is kept as it was written (an
// imported one included) and routing skips it: this server runs no
// browser executor, so the next channel serves and nothing is sent from
// elsewhere in its place. A machine channel without a machine is kept
// unbound the same way (the import writes those whose computer it does
// not pair) until a computer is chosen.
func location(w http.ResponseWriter, mode, machine string) (domain.Location, bool) {
	switch mode {
	case "", modeServer:
		return domain.Location{Kind: egressdomain.LocationServer}, true
	case modeClient:
		return domain.Location{Kind: egressdomain.LocationBrowser}, true
	case modeMachine:
		return domain.Location{Kind: egressdomain.LocationMachine, Machine: kernel.MachineID(machine)}, true
	default:
		fail(w, http.StatusBadRequest, "execution_mode must be server, client or machine")
	}
	return domain.Location{}, false
}

// validURL answers the old 400 for a base URL the channel would refuse,
// before the execution mode is checked, as the old handlers did.
func validURL(w http.ResponseWriter, raw string) bool {
	if _, err := domain.ParseBaseURL(raw); err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

// primary is the channel's call format: the first servable listed one, or
// openai when none is (model/app newProvider). A channel listing only
// openai-response is created as the old one was and routing skips it
// until a Responses client exists.
func primary(fs []domain.Format) domain.Format {
	if i := slices.IndexFunc(fs, domain.Servable); i >= 0 {
		return fs[i]
	}
	return domain.FormatOpenAI
}

// channelErr answers a failed channel write: refused endpoints are the old
// 422 invalid_endpoints, an unknown, revoked or someone else's machine the
// old 404 MACHINE_NOT_FOUND, an invalid field a 400 with its text.
func (d *deps) channelErr(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidEndpoints):
		invalidEndpoints(w, err)
	case errors.Is(err, modelapp.ErrNotFound):
		failCode(w, http.StatusNotFound, "MACHINE_NOT_FOUND", "machine not found")
	case errors.Is(err, domain.ErrInvalidBaseURL), errors.Is(err, domain.ErrInvalidFormat),
		errors.Is(err, domain.ErrUnsupportedFormat), errors.Is(err, domain.ErrInvalidFormats),
		errors.Is(err, domain.ErrInvalidClientKey), errors.Is(err, domain.ErrInvalidCredential),
		errors.Is(err, domain.ErrInvalidRoutingPolicy),
		errors.Is(err, modelapp.ErrInvalid), errors.Is(err, domain.ErrDeployAddress):
		fail(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, modelapp.ErrConflict):
		fail(w, http.StatusConflict, "provider was changed concurrently")
	default:
		d.internal(w, r, err)
	}
}

func (d *deps) createProvider(w http.ResponseWriter, r *http.Request) {
	owner, ok := d.owner(w, r)
	if !ok {
		return
	}
	var b createProviderBody
	if !decode(w, r, &b) {
		return
	}
	if b.ID == "" || b.Name == "" {
		fail(w, http.StatusBadRequest, "id and name are required")
		return
	}
	if d.settings.Reserved(b.ID) {
		fail(w, http.StatusConflict, "id is taken by an official channel")
		return
	}
	if !validURL(w, b.BaseURL) {
		return
	}
	loc, ok := location(w, b.ExecutionMode, b.MachineID)
	if !ok {
		return
	}
	rp, ok := routingPolicyField(w, b.RoutingPolicy)
	if !ok {
		return
	}
	fs := providerFormats(b.SupportedFormats)
	in := modelapp.CreateChannelInput{Scope: domain.OwnerScope(owner), Name: b.Name, BaseURL: b.BaseURL,
		Format: primary(fs), Location: loc, ClientKey: b.ID, Formats: fs, InlineImages: b.InlineImages,
		Disabled: b.Enabled != nil && !*b.Enabled, NoKey: b.APIKey == nil || *b.APIKey == "",
		Endpoints: endpointsIn(b.Endpoints)}
	if rp != nil {
		in.RoutingOverrides = *rp
	}
	if !in.NoKey {
		in.Key = modelapp.Key{Plain: kernel.NewSecret(*b.APIKey)}
	}
	_, err := d.channels.Create(r.Context(), in)
	if errors.Is(err, modelapp.ErrConflict) {
		fail(w, http.StatusConflict, "provider already exists")
		return
	}
	if err != nil {
		d.channelErr(w, r, err)
		return
	}
	d.providerWritten(w, r, owner, http.StatusCreated, b.ID)
}

// providerWritten answers a provider write with the provider as the list
// now shows it.
func (d *deps) providerWritten(w http.ResponseWriter, r *http.Request, owner kernel.OwnerID, status int, key string) {
	p, err := d.provider(r.Context(), owner, key)
	if err != nil {
		d.internal(w, r, err)
		return
	}
	kit.JSON(w, status, p)
}
