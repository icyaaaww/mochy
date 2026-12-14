package httpapi_test

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/mochyai/mochy/internal/agent/app"
	"github.com/mochyai/mochy/internal/agent/domain"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
)

// mem is one in-memory store behind the fake ports. Tests are sequential.
type mem struct {
	presets map[domain.PresetID]domain.Preset
	drafts  map[kernel.TreeID]domain.Draft
	stamp   time.Time
}

func newMem() *mem {
	return &mem{presets: map[domain.PresetID]domain.Preset{}, drafts: map[kernel.TreeID]domain.Draft{}}
}

func (m *mem) Get(_ context.Context, _ kernel.OwnerID, id domain.PresetID) (domain.Preset, error) {
	p, ok := m.presets[id]
	if !ok {
		return domain.Preset{}, domain.ErrPresetNotFound
	}
	return p, nil
}

func (m *mem) List(context.Context, kernel.OwnerID) ([]domain.Preset, error) {
	var out []domain.Preset
	for _, p := range m.presets {
		out = append(out, p)
	}
	return out, nil
}

func (m *mem) ListAt(_ store.Snapshot, o kernel.OwnerID) ([]domain.Preset, error) {
	return m.List(context.Background(), o)
}

func (m *mem) Reorder(_ context.Context, _ kernel.OwnerID, order []domain.PresetID) error {
	var cur []domain.PresetID
	for id := range m.presets {
		cur = append(cur, id)
	}
	if err := domain.CheckOrder(cur, order); err != nil {
		return err
	}
	for i, id := range order {
		m.presets[id] = m.presets[id].AtPosition(int64(i))
	}
	return nil
}

func (m *mem) Create(_ context.Context, p domain.Preset) (domain.Preset, error) {
	if cur, ok := m.presets[p.ID()]; ok {
		if reflect.DeepEqual(cur.Spec(), p.Spec()) {
			return cur, nil
		}
		return domain.Preset{}, domain.ErrConflict
	}
	for _, cur := range m.presets {
		if cur.Spec().Name == p.Spec().Name {
			return domain.Preset{}, domain.ErrNameTaken
		}
	}
	m.presets[p.ID()] = p
	return p, nil
}

func (m *mem) Save(_ context.Context, _ kernel.OwnerID, id domain.PresetID, expected int64, s domain.Spec) (domain.Preset, error) {
	cur, ok := m.presets[id]
	switch {
	case !ok:
		return domain.Preset{}, domain.ErrPresetNotFound
	case cur.Version() != expected:
		return domain.Preset{}, domain.ErrConflict
	}
	next, _, err := cur.Replace(s)
	if err != nil {
		return domain.Preset{}, err
	}
	return m.put(next, expected)
}

// put writes p over the row at expected.
func (m *mem) put(p domain.Preset, expected int64) (domain.Preset, error) {
	cur, ok := m.presets[p.ID()]
	switch {
	case !ok:
		return domain.Preset{}, domain.ErrPresetNotFound
	case cur.Version() != expected:
		return domain.Preset{}, domain.ErrConflict
	}
	for id, other := range m.presets {
		if id != p.ID() && other.Spec().Name == p.Spec().Name {
			return domain.Preset{}, domain.ErrNameTaken
		}
	}
	if !m.stamp.IsZero() {
		p = p.Stamped(cur.View().CreatedAt, m.stamp)
	}
	m.presets[p.ID()] = p
	return p, nil
}

func (m *mem) Patch(ctx context.Context, _ kernel.OwnerID, id domain.PresetID, expected int64, name *string, ov domain.PresetOverrides) (domain.Preset, error) {
	cur, ok := m.presets[id]
	switch {
	case !ok:
		return domain.Preset{}, domain.ErrPresetNotFound
	case cur.Version() != expected:
		return domain.Preset{}, domain.ErrConflict
	}
	next, _, err := cur.ApplyOverrides(ov, name)
	if err != nil {
		return domain.Preset{}, err
	}
	return m.put(next, expected)
}

func (m *mem) Delete(_ context.Context, _ kernel.OwnerID, id domain.PresetID, expected int64) error {
	cur, ok := m.presets[id]
	switch {
	case !ok:
		return domain.ErrPresetNotFound
	case cur.Version() != expected:
		return domain.ErrConflict
	}
	delete(m.presets, id)
	return nil
}

type memTx struct{ store.TxSeal }

func (memTx) OnCommit(func())       {}
func (memTx) Done() <-chan struct{} { return nil }

func (m *mem) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, _ ...store.TxOption) error {
	return fn(ctx, memTx{})
}

func (m *mem) Bind(store.Tx) app.Repos { return app.Repos{Drafts: memDrafts{m}} }

func (m *mem) Promote(_ context.Context, up domain.Preset, baseVersion int64, _ kernel.OwnerID, tree kernel.TreeID, dv int64) (domain.Preset, error) {
	if d, ok := m.drafts[tree]; !ok || d.Version() != dv {
		return domain.Preset{}, domain.ErrConflict
	}
	stored, err := m.put(up, baseVersion)
	if err != nil {
		return domain.Preset{}, err
	}
	delete(m.drafts, tree)
	return stored, nil
}

func (m *mem) SaveAs(ctx context.Context, p domain.Preset, _ kernel.OwnerID, tree kernel.TreeID, dv int64) (domain.Preset, error) {
	if d, ok := m.drafts[tree]; !ok || d.Version() != dv {
		return domain.Preset{}, domain.ErrConflict
	}
	stored, err := m.Create(ctx, p)
	if err == nil {
		delete(m.drafts, tree)
	}
	return stored, err
}

type memDrafts struct{ m *mem }

func (d memDrafts) Get(_ kernel.OwnerID, tree kernel.TreeID) (*domain.Draft, error) {
	dr, ok := d.m.drafts[tree]
	if !ok {
		return nil, nil
	}
	return &dr, nil
}

func (d memDrafts) Save(dr domain.Draft, expected int64) error {
	cur, ok := d.m.drafts[dr.Tree()]
	if (expected == 0 && ok) || (expected != 0 && (!ok || cur.Version() != expected)) {
		return domain.ErrConflict
	}
	d.m.drafts[dr.Tree()] = dr
	return nil
}

func (d memDrafts) Delete(_ kernel.OwnerID, tree kernel.TreeID, expected int64) error {
	cur, ok := d.m.drafts[tree]
	switch {
	case !ok:
		return domain.ErrDraftNotFound
	case cur.Version() != expected:
		return domain.ErrConflict
	}
	delete(d.m.drafts, tree)
	return nil
}

func (d memDrafts) DeleteTree(tree kernel.TreeID) error {
	delete(d.m.drafts, tree)
	return nil
}

var errUnknownModel = errors.New("fake: unknown model")

// catalog knows model-1 with every thinking level; groups knows any group.
// TreeOwner is conversation's trees: t1 and t2 are alice's, bob is bob's,
// any other is missing.
func (m *mem) TreeOwner(_ context.Context, t kernel.TreeID) (kernel.OwnerID, error) {
	switch t {
	case "t1", "t2":
		return "alice", nil
	case "bob":
		return "bob", nil
	}
	return "", convdomain.ErrTreeNotFound
}

type catalog struct{}

func (catalog) Capabilities(_ context.Context, _ kernel.OwnerID, m modeldomain.ModelID) (modelapp.Capabilities, error) {
	if m != "model-1" {
		return modelapp.Capabilities{}, errUnknownModel
	}
	c := modelapp.Capabilities{ContextWindow: 1000}
	c.Thinking.Levels = kernel.ThinkingLevels
	return c, nil
}

var errUnknownGroup = errors.New("unknown tool group")

// KnownGroups knows fs, shell, todo, delegation, sessions, interaction, and web.
func (catalog) KnownGroups(groups []string) error {
	for _, g := range groups {
		switch g {
		case "fs", "shell", "todo", "delegation", "sessions", "interaction", "web", "runner", "agent":
		default:
			return errUnknownGroup
		}
	}
	return nil
}

// skills serves one good global skill and one broken user skill.
type skills struct{}

var goodSkill = []byte("---\nname: pdf\ndescription: Read PDFs.\n---\nbody\n")

func (skills) List() []app.SkillFile { return []app.SkillFile{{Name: "pdf", Content: goodSkill}} }

type userSkills struct{}

func (userSkills) List(context.Context, kernel.OwnerID) ([]app.SkillFile, error) {
	return []app.SkillFile{{Name: "broken", Content: []byte("no front matter")}}, nil
}
