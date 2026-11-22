package httpapi

import (
	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// The JSON shapes of the API. Keys never appear: a channel shows only its
// key kind and hint.

type locationJSON struct {
	Kind    egressdomain.Location `json:"kind"`
	Machine kernel.MachineID      `json:"machine_id,omitempty"`
}

func (l locationJSON) domain() domain.Location {
	return domain.Location{Kind: l.Kind, Machine: l.Machine}
}

type channelJSON struct {
	ID       domain.ChannelID     `json:"id"`
	Scope    string               `json:"scope"`
	Name     string               `json:"name"`
	BaseURL  string               `json:"base_url"`
	Format   domain.Format        `json:"format"`
	Params   domain.DialectParams `json:"params,omitempty"`
	Location locationJSON         `json:"location"`
	KeyKind  domain.RefKind       `json:"key_kind"`
	KeyHint  string               `json:"key_hint,omitempty"`
	State    domain.ChannelState  `json:"state"`
	Version  int                  `json:"version"`
	// The compat fields of the old provider shape.
	Key           string                   `json:"key"`
	Formats       []domain.Format          `json:"formats"`
	InlineImages  bool                     `json:"inline_images"`
	HasKey        bool                     `json:"has_api_key"`
	RoutingPolicy *domain.RoutingOverrides `json:"routing_policy,omitempty"`
}

// scopeName is "system" or "owner"; the owner is always the caller.
func scopeName(s domain.Scope) string {
	if s.IsSystem() {
		return "system"
	}
	return "owner"
}

func channelOf(v app.ChannelView) channelJSON {
	var rp *domain.RoutingOverrides
	if !v.RoutingOverrides.Empty() {
		ov := v.RoutingOverrides
		rp = &ov
	}
	return channelJSON{ID: v.ID, Scope: scopeName(v.Scope), Name: v.Name, BaseURL: v.BaseURL, Format: v.Format,
		Params: v.Params, Location: locationJSON{Kind: v.Location.Kind, Machine: v.Location.Machine},
		KeyKind: v.KeyKind, KeyHint: v.KeyHint, State: v.State, Version: v.Version,
		Key: v.Key, Formats: v.Formats, InlineImages: v.InlineImages, HasKey: v.HasKey, RoutingPolicy: rp}
}

// keyJSON is a plaintext key or the name of an environment variable.
type keyJSON struct {
	Plain string `json:"plain,omitempty"`
	Env   string `json:"env,omitempty"`
}

func (k keyJSON) app() app.Key { return app.Key{Plain: kernel.NewSecret(k.Plain), EnvName: k.Env} }

type capsJSON struct {
	In              []domain.Modality      `json:"in"`
	Out             []domain.Modality      `json:"out"`
	ThinkingLevels  []kernel.ThinkingLevel `json:"thinking_levels"`
	ThinkingDefault kernel.ThinkingLevel   `json:"thinking_default"`
	ContextWindow   int                    `json:"context_window"`
	MaxOutput       int                    `json:"max_output"`
}

func (c capsJSON) domain() domain.Capabilities {
	return domain.Capabilities{
		Modalities: domain.Modalities{In: c.In, Out: c.Out},
		Thinking:   domain.ThinkingSupport{Levels: c.ThinkingLevels, Default: c.ThinkingDefault},
		Limits:     domain.Limits{ContextWindow: c.ContextWindow, MaxOutput: c.MaxOutput},
	}
}

func capsOf(c domain.Capabilities) capsJSON {
	return capsJSON{In: c.Modalities.In, Out: c.Modalities.Out, ThinkingLevels: c.Thinking.Levels,
		ThinkingDefault: c.Thinking.Default, ContextWindow: c.Limits.ContextWindow, MaxOutput: c.Limits.MaxOutput}
}

type bindingJSON struct {
	Channel  domain.ChannelID `json:"channel"`
	Upstream string           `json:"upstream"`
	Formats  []domain.Format  `json:"formats,omitempty"`
}

type modelJSON struct {
	ID            domain.ModelID `json:"id"`
	Scope         string         `json:"scope"`
	Name          string         `json:"name"`
	Bindings      []bindingJSON  `json:"bindings"`
	Caps          capsJSON       `json:"capabilities"`
	Version       int            `json:"version"`
	Key           string         `json:"key"`
	ContextWindow int            `json:"context_window"`
}

func modelOf(v app.ModelView) modelJSON {
	bs := make([]bindingJSON, len(v.Bindings))
	for i, b := range v.Bindings {
		bs[i] = bindingJSON{Channel: b.Channel, Upstream: b.Upstream, Formats: b.Formats.Formats()}
	}
	return modelJSON{ID: v.ID, Scope: scopeName(v.Scope), Name: v.Name, Bindings: bs, Caps: capsOf(v.Caps),
		Version: v.Version, Key: v.Key, ContextWindow: v.ContextWindow}
}
