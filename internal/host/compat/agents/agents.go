// Package agents is the old /v1/agents, /v1/registry and /v1/skills
// contract over agent/app (old internal/api/agent_handler.go and
// skill_handler.go): an old agent is a user preset, its model the catalog
// key the old frontend chose, its thinking the stored level word, its tools
// the old group names. Writes carry no version, so each reads the current
// one and the later write stays.
package agents

import (
	"context"
	"log/slog"
	"net/http"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// The use cases the routes call, each with only the method used.
type (
	lister interface {
		Do(ctx context.Context, p kernel.Principal) ([]domain.PresetView, error)
	}
	getter interface {
		Do(ctx context.Context, p kernel.Principal, id domain.PresetID) (domain.PresetView, error)
	}
	creator interface {
		Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec) (domain.PresetView, error)
	}
	updater interface {
		Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec, version int64) (domain.PresetView, error)
	}
	deleter interface {
		Do(ctx context.Context, p kernel.Principal, id domain.PresetID, version int64) error
	}
	reorderer interface {
		Do(ctx context.Context, p kernel.Principal, order []domain.PresetID) error
	}
	skills interface {
		Do(ctx context.Context, p kernel.Principal) ([]domain.Skill, []agentapp.SkillProblem, error)
		Get(ctx context.Context, p kernel.Principal, name domain.SkillName) (agentapp.SkillDetail, error)
	}
	defaults interface{ Do() domain.Spec }
	models   interface {
		List(ctx context.Context, owner kernel.OwnerID) ([]modelapp.ModelEntry, error)
	}
)

type deps struct {
	list     lister
	get      getter
	create   creator
	update   updater
	del      deleter
	reorder  reorderer
	skills   skills
	defaults defaults
	models   models
	groups   groupNames
	model    string
	log      *slog.Logger
}

// Register mounts the old agent, registry and skill routes on mux. Without
// the agent use cases nothing is mounted and the routes stay on the
// fallback.
func Register(mux *http.ServeMux, s kit.Services) {
	a := s.Agents
	if a.List == nil || a.Get == nil || a.Create == nil || a.Update == nil || a.Delete == nil ||
		a.Reorder == nil || a.Skills == nil || a.Defaults == nil || s.Models == nil {
		return
	}
	d := &deps{list: a.List, get: a.Get, create: a.Create, update: a.Update, del: a.Delete, reorder: a.Reorder,
		skills: a.Skills, defaults: a.Defaults, models: s.Models, model: a.DefaultModel,
		groups: newGroupNames(a.Groups, a.ClientGroups), log: s.Log()}
	d.register(mux)
}

func (d *deps) register(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/agents", d.listAgents)
	mux.HandleFunc("POST /v1/agents", d.createAgent)
	mux.HandleFunc("POST /v1/agents/reorder", d.reorderAgents)
	mux.HandleFunc("GET /v1/agents/{id}", d.getAgent)
	mux.HandleFunc("PUT /v1/agents/{id}", d.updateAgent)
	mux.HandleFunc("DELETE /v1/agents/{id}", d.deleteAgent)
	mux.HandleFunc("GET /v1/registry/tools", d.registryTools)
	mux.HandleFunc("GET /v1/registry/skills", d.registrySkills)
	mux.HandleFunc("GET /v1/skills", d.skillCatalog)
	mux.HandleFunc("GET /v1/skills/{name}", d.skillDetail)
}
