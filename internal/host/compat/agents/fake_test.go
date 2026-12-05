package agents

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// fakeAgents is every agent use case over one map. conflicts is how many
// version-checked writes fail with ErrConflict before one succeeds, as a
// concurrent writer would make them.
type fakeAgents struct {
	presets   map[domain.PresetID]domain.PresetView
	order     []domain.PresetID
	conflicts int
	skills    []domain.Skill
	problems  []agentapp.SkillProblem
	detail    map[domain.SkillName]agentapp.SkillDetail
	// saved are the Specs handed to create and update, in order.
	saved []domain.Spec
}

func newFakeAgents() *fakeAgents {
	return &fakeAgents{presets: map[domain.PresetID]domain.PresetView{}}
}

func (f *fakeAgents) List(context.Context, kernel.Principal) ([]domain.PresetView, error) {
	out := make([]domain.PresetView, 0, len(f.order))
	for _, id := range f.order {
		out = append(out, f.presets[id])
	}
	return out, nil
}

func (f *fakeAgents) get(id domain.PresetID) (domain.PresetView, error) {
	v, ok := f.presets[id]
	if !ok {
		return domain.PresetView{}, domain.ErrPresetNotFound
	}
	return v, nil
}

func (f *fakeAgents) cas(id domain.PresetID, version int64) error {
	v, err := f.get(id)
	if err != nil {
		return err
	}
	if f.conflicts > 0 {
		f.conflicts--
		v.Ref.Version++
		f.presets[id] = v
		return domain.ErrConflict
	}
	if v.Ref.Version != version {
		return domain.ErrConflict
	}
	return nil
}

func (f *fakeAgents) put(id domain.PresetID, s domain.Spec, version int64) (domain.PresetView, error) {
	if err := domain.ValidateSpec(s); err != nil {
		return domain.PresetView{}, err
	}
	for _, v := range f.presets {
		if v.Ref.ID != id && v.Spec.Name == s.Name {
			return domain.PresetView{}, domain.ErrNameTaken
		}
	}
	f.saved = append(f.saved, s)
	v := domain.PresetView{Ref: domain.PresetRef{Kind: domain.RefUser, ID: id, Version: version}, Spec: s}
	f.presets[id] = v
	return v, nil
}

type creatorFunc func(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec) (domain.PresetView, error)

func (c creatorFunc) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec) (domain.PresetView, error) {
	return c(ctx, p, id, s)
}

type getterFunc func(ctx context.Context, p kernel.Principal, id domain.PresetID) (domain.PresetView, error)

func (g getterFunc) Do(ctx context.Context, p kernel.Principal, id domain.PresetID) (domain.PresetView, error) {
	return g(ctx, p, id)
}

type updaterFunc func(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec, version int64) (domain.PresetView, error)

func (u updaterFunc) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, s domain.Spec, version int64) (domain.PresetView, error) {
	return u(ctx, p, id, s, version)
}

type deleterFunc func(ctx context.Context, p kernel.Principal, id domain.PresetID, version int64) error

func (d deleterFunc) Do(ctx context.Context, p kernel.Principal, id domain.PresetID, version int64) error {
	return d(ctx, p, id, version)
}

type listerFunc func(ctx context.Context, p kernel.Principal) ([]domain.PresetView, error)

func (l listerFunc) Do(ctx context.Context, p kernel.Principal) ([]domain.PresetView, error) {
	return l(ctx, p)
}

func (f *fakeAgents) Do(context.Context, kernel.Principal) ([]domain.Skill, []agentapp.SkillProblem, error) {
	return f.skills, f.problems, nil
}

func (f *fakeAgents) Get(_ context.Context, _ kernel.Principal, name domain.SkillName) (agentapp.SkillDetail, error) {
	d, ok := f.detail[name]
	if !ok {
		return agentapp.SkillDetail{}, domain.ErrUnknownSkill
	}
	return d, nil
}

type noDefaults struct{}

func (noDefaults) Do() domain.Spec { return domain.Spec{} }

type fakeModels []modelapp.ModelEntry

func (m fakeModels) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	return m, nil
}

type noReorder struct{}

func (noReorder) Do(context.Context, kernel.Principal, []domain.PresetID) error { return nil }

// server is the agent routes over f with the catalog models.
func server(f *fakeAgents, models fakeModels) http.Handler {
	d := &deps{
		list: listerFunc(f.List),
		get: getterFunc(func(_ context.Context, _ kernel.Principal, id domain.PresetID) (domain.PresetView, error) {
			return f.get(id)
		}),
		create: creatorFunc(func(_ context.Context, _ kernel.Principal, id domain.PresetID, s domain.Spec) (domain.PresetView, error) {
			v, err := f.put(id, s, 1)
			if err == nil {
				f.order = append(f.order, id)
			}
			return v, err
		}),
		update: updaterFunc(func(_ context.Context, _ kernel.Principal, id domain.PresetID, s domain.Spec, version int64) (domain.PresetView, error) {
			if err := f.cas(id, version); err != nil {
				return domain.PresetView{}, err
			}
			return f.put(id, s, version+1)
		}),
		del: deleterFunc(func(_ context.Context, _ kernel.Principal, id domain.PresetID, version int64) error {
			if err := f.cas(id, version); err != nil {
				return err
			}
			delete(f.presets, id)
			f.order = slices.DeleteFunc(f.order, func(x domain.PresetID) bool { return x == id })
			return nil
		}),
		reorder: noReorder{}, skills: f, defaults: noDefaults{},
		models: models, groups: newGroupNames([]string{"fs", "shell", "todo", "web"}, nil),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	mux := http.NewServeMux()
	d.register(mux)
	return mux
}

// call sends method path body as alice and returns the status and body.
func call(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r = r.WithContext(identity.WithPrincipal(r.Context(), kernel.Principal{Owner: "alice"}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}
