// Package models is the old /v1/models, /v1/providers (with the known
// channels and their reads, main #161) and /v1/request-formats contract
// over model/app: a catalog model and a
// provider are addressed by the client key the old frontend chose, and
// bodies, status codes and error texts are those of the old
// internal/api/model_handler.go and provider_handler.go. A provider is a
// channel; a provider's bindings are the catalog models bound to it.
package models

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type catalog interface {
	List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	CreateModel(ctx context.Context, in modelapp.CreateModelInput) (modelapp.ModelView, error)
	UpdateModel(ctx context.Context, in modelapp.UpdateModelInput) (modelapp.ModelView, error)
	Delete(ctx context.Context, scope domain.Scope, id domain.ModelID, version int) error
	BindUpstream(ctx context.Context, scope domain.Scope, id domain.ModelID, version int, b domain.ModelBinding) (modelapp.ModelView, error)
	UnbindUpstream(ctx context.Context, scope domain.Scope, id domain.ModelID, version int, ref domain.BindingRef) (modelapp.ModelView, error)
	SetBindingFormats(ctx context.Context, scope domain.Scope, id domain.ModelID, version int, ref domain.BindingRef, fs []domain.Format) (modelapp.ModelView, error)
	Presets() []modelapp.DefaultModel
}

type channels interface {
	List(ctx context.Context, scope domain.Scope) ([]modelapp.ChannelView, error)
	Create(ctx context.Context, in modelapp.CreateChannelInput) (modelapp.ChannelView, error)
	Update(ctx context.Context, in modelapp.UpdateChannelInput) (modelapp.ChannelView, error)
	Delete(ctx context.Context, scope domain.Scope, id domain.ChannelID, version int) error
	AddUnlinked(ctx context.Context, scope domain.Scope, id domain.ChannelID, version int, b domain.UnlinkedBinding) (modelapp.ChannelView, error)
	SetUnlinkedFormats(ctx context.Context, scope domain.Scope, id domain.ChannelID, version int, upstream string, fs domain.FormatSet) (modelapp.ChannelView, error)
	RemoveUnlinked(ctx context.Context, scope domain.Scope, id domain.ChannelID, version int, upstream string) (modelapp.ChannelView, error)
}

type settings interface {
	ModelByKey(ctx context.Context, owner kernel.OwnerID, key string) (modelapp.ModelView, error)
	ChannelByKey(ctx context.Context, owner kernel.OwnerID, key string) (modelapp.ChannelView, error)
	ChannelOrder(ctx context.Context, owner kernel.OwnerID) ([]string, error)
	ReorderChannels(ctx context.Context, owner kernel.OwnerID, keys []string) error
	OfficialChannels(ctx context.Context, owner kernel.OwnerID) ([]modelapp.OfficialChannel, error)
	Reserved(key string) bool
	ReorderModels(ctx context.Context, owner kernel.OwnerID, keys []string) error
	ResetCatalog(ctx context.Context, owner kernel.OwnerID) error
	ResetChannels(ctx context.Context, owner kernel.OwnerID) error
	RoutingPolicy(ctx context.Context, owner kernel.OwnerID) (domain.RoutingPolicy, error)
	UpdateRoutingPolicy(ctx context.Context, owner kernel.OwnerID, patch domain.RoutingOverrides) (domain.RoutingPolicy, error)
}

type router interface {
	Preview(ctx context.Context, owner kernel.OwnerID, model domain.ModelID, branch kernel.BranchID, thinking kernel.ThinkingLevel) (modelapp.Preview, error)
}

// balances reads an owner's balance in micro-credits on a deployment
// channel, granting grant on the first read (usage's Balance).
type balances interface {
	Do(ctx context.Context, owner kernel.OwnerID, channel string, grant int64) (int64, error)
}

// probe reads a channel's model list, key and balance (main #161).
type probe interface {
	Probe(ctx context.Context, owner kernel.OwnerID, t modelapp.ProbeTarget) (domain.ProbeResult, error)
	Balance(ctx context.Context, owner kernel.OwnerID, t modelapp.ProbeTarget) (*domain.ChannelBalance, error)
}

type deps struct {
	catalog  catalog
	channels channels
	settings settings
	router   router
	balances balances
	// probe is nil when channels cannot be read; the known channel list
	// is served either way.
	probe probe
	// officialModel are the keys of the models only the deployment's
	// channels serve: the old system listed them apart from the user's
	// catalog, so these routes neither list nor change them.
	officialModel map[string]bool
	log           *slog.Logger
}

func set(keys []string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// Register mounts the old model and provider routes on mux. Without the
// model use cases nothing is mounted and the routes stay on the fallback.
func Register(mux *http.ServeMux, s kit.Services) {
	if s.Models == nil || s.Channels == nil || s.ModelSettings == nil || s.Router == nil {
		return
	}
	d := &deps{catalog: s.Models, channels: s.Channels, settings: s.ModelSettings, router: s.Router, balances: s.Balance,
		officialModel: set(s.OfficialModels), log: s.Log()}
	if s.Probe != nil {
		d.probe = s.Probe
	}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/models", d.listModels)
	mux.HandleFunc("POST /v1/models", d.createModel)
	mux.HandleFunc("GET /v1/models/presets", d.listPresets)
	mux.HandleFunc("POST /v1/models/reorder", d.reorderModels)
	mux.HandleFunc("POST /v1/models/reset", d.resetModels)
	// A path value is the decoded segment, so an escaped '/' stays in the id.
	mux.HandleFunc("PUT /v1/models/{id}", d.updateModel)
	mux.HandleFunc("DELETE /v1/models/{id}", d.deleteModel)
	mux.HandleFunc("GET /v1/models/{id}/route", d.route)
	mux.HandleFunc("GET /v1/models/{id}/thinking", d.thinking)

	mux.HandleFunc("GET /v1/providers", d.listProviders)
	mux.HandleFunc("POST /v1/providers", d.createProvider)
	mux.HandleFunc("GET /v1/providers/official", d.listOfficial)
	mux.HandleFunc("POST /v1/providers/reorder", d.reorderProviders)
	mux.HandleFunc("POST /v1/providers/reset", d.resetProviders)
	mux.HandleFunc("PUT /v1/providers/{id}", d.updateProvider)
	mux.HandleFunc("DELETE /v1/providers/{id}", d.deleteProvider)
	mux.HandleFunc("POST /v1/providers/{providerId}/bindings", d.addBinding)
	mux.HandleFunc("PUT /v1/providers/{providerId}/bindings/{modelId}", d.updateBinding)
	mux.HandleFunc("DELETE /v1/providers/{providerId}/bindings/{modelId}", d.deleteBinding)
	// The empty model segment the old client builds for an unlinked id.
	mux.HandleFunc("PUT /v1/providers/{providerId}/bindings/{$}", d.updateUnlinked)
	mux.HandleFunc("DELETE /v1/providers/{providerId}/bindings/{$}", d.deleteUnlinked)
	mux.HandleFunc("GET /v1/request-formats", d.listFormats)
	mux.HandleFunc("GET /v1/routing-policy", d.getRoutingPolicy)
	mux.HandleFunc("PUT /v1/routing-policy", d.updateRoutingPolicy)

	mux.HandleFunc("GET /v1/providers/presets", d.listChannelPresets)
	if d.probe != nil {
		mux.HandleFunc("POST /v1/providers/probe", d.probeChannel)
		mux.HandleFunc("GET /v1/providers/{id}/balance", d.balance)
	}
}
