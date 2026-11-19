package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// fallbackWindow and fallbackOutput are the limits of a catalog model
// created without declared capabilities: the old catalog carried none.
const (
	fallbackWindow = 128000
	fallbackOutput = 8192
)

// UndeclaredCaps are the capabilities of a model created without any: no
// declared input (so every modality is accepted), text out, thinking that
// follows the family of its client key, and limits from the display window
// when one is given.
func UndeclaredCaps(key string, window int) domain.Capabilities {
	w := window
	if w <= 0 {
		w = fallbackWindow
	}
	return domain.Capabilities{
		Modalities: domain.Modalities{Out: []domain.Modality{domain.ModalityText}},
		Limits:     domain.Limits{ContextWindow: w, MaxOutput: min(fallbackOutput, w)},
	}
}

// invalid wraps a domain validation error so it also reads as ErrInvalid.
func invalid(err error) error {
	if err == nil || errors.Is(err, ErrInvalid) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrInvalid, err)
}

func newKeyedModel(scope domain.Scope, key, name string, window int, caps domain.Capabilities) (*domain.CatalogModel, error) {
	if key == "" || name == "" {
		return nil, fmt.Errorf("%w: id and name are required", ErrInvalid)
	}
	if caps.Limits == (domain.Limits{}) {
		t := caps.Thinking
		caps = UndeclaredCaps(key, window)
		caps.Thinking = t
	}
	m, err := domain.NewCatalogModel(domain.ModelID(mintID("mdl")), scope, name, caps)
	if err != nil {
		return nil, invalid(err)
	}
	for _, f := range []func() error{
		func() error { return m.SetClientKey(key) },
		func() error { return m.SetContextWindow(window) },
	} {
		if err := f(); err != nil {
			return nil, invalid(err)
		}
	}
	return m, nil
}

// CreateModelInput is a catalog model addressed by a client key. Caps
// zero means undeclared.
type CreateModelInput struct {
	Scope         domain.Scope
	Key, Name     string
	Description   string
	ContextWindow int
	Priority      domain.Priority
	Caps          domain.Capabilities
}

// CreateModel creates a keyed catalog model (code:model#74): key and name
// are required, a negative window is ErrInvalid and a key the owner
// already uses is ErrConflict.
func (s *Catalog) CreateModel(ctx context.Context, in CreateModelInput) (ModelView, error) {
	if err := s.opts.ensure(ctx, in.Scope.Owner()); err != nil {
		return ModelView{}, err
	}
	m, err := newKeyedModel(in.Scope, in.Key, in.Name, in.ContextWindow, in.Caps)
	if err != nil {
		return ModelView{}, err
	}
	m.SetDescription(in.Description)
	m.SetPriority(in.Priority)
	if err := s.models.Save(ctx, m); err != nil {
		return ModelView{}, err
	}
	return modelViewOf(m), nil
}

// UpdateModelInput changes only the fields that are set. ContextWindow 0
// clears the window; a negative one is ErrInvalid.
type UpdateModelInput struct {
	Scope         domain.Scope
	ID            domain.ModelID
	Version       int
	Name          *string
	Description   *string
	ContextWindow *int
	Priority      *domain.Priority
	Caps          *domain.Capabilities
}

func (s *Catalog) UpdateModel(ctx context.Context, in UpdateModelInput) (ModelView, error) {
	return s.apply(ctx, in.Scope, in.ID, in.Version, func(m *domain.CatalogModel) error {
		if in.Name != nil {
			m.Rename(*in.Name)
		}
		if in.Description != nil {
			m.SetDescription(*in.Description)
		}
		if in.ContextWindow != nil {
			if err := m.SetContextWindow(*in.ContextWindow); err != nil {
				return invalid(err)
			}
		}
		if in.Priority != nil {
			m.SetPriority(*in.Priority)
		}
		if in.Caps != nil {
			return m.SetCapabilities(*in.Caps)
		}
		return nil
	})
}

// BindUpstream binds ch under upstream through the format subset fs; the
// channel may already serve the model under another upstream name.
func (s *Catalog) BindUpstream(ctx context.Context, scope domain.Scope, id domain.ModelID, version int,
	b domain.ModelBinding) (ModelView, error) {
	return s.apply(ctx, scope, id, version, func(m *domain.CatalogModel) error {
		c, err := s.channels.Get(ctx, scope, b.Channel)
		if err != nil {
			return err
		}
		return m.Bind(b, c.Scope(), c.Formats()...)
	})
}

// UnbindUpstream removes one binding and keeps the channel's others.
func (s *Catalog) UnbindUpstream(ctx context.Context, scope domain.Scope, id domain.ModelID, version int,
	ref domain.BindingRef) (ModelView, error) {
	return s.apply(ctx, scope, id, version, func(m *domain.CatalogModel) error { return m.UnbindUpstream(ref) })
}

func (s *Catalog) SetBindingFormats(ctx context.Context, scope domain.Scope, id domain.ModelID, version int,
	ref domain.BindingRef, fs []domain.Format) (ModelView, error) {
	set, err := domain.NewFormatSet(fs)
	if err != nil {
		return ModelView{}, err
	}
	return s.apply(ctx, scope, id, version, func(m *domain.CatalogModel) error {
		c, err := s.channels.Get(ctx, scope, ref.Channel)
		if err != nil {
			return err
		}
		return m.SetBindingFormats(ref, set, c.Formats()...)
	})
}

// FindModel resolves a catalog id first, then a client key, then a name.
func FindModel(entries []ModelEntry, s string) *ModelEntry {
	for _, match := range []func(ModelEntry) bool{
		func(e ModelEntry) bool { return string(e.ID) == s },
		func(e ModelEntry) bool { return e.Key == s },
		func(e ModelEntry) bool { return e.Name == s },
	} {
		for i := range entries {
			if match(entries[i]) {
				return &entries[i]
			}
		}
	}
	return nil
}

// AcceptsImages reports whether the owner's model id takes image input,
// and its catalog name for a refusal. A model the catalog cannot show is
// left to the run: it accepts.
func (s *Catalog) AcceptsImages(ctx context.Context, owner kernel.OwnerID, id domain.ModelID) (string, bool, error) {
	ok, err := s.Accepts(ctx, owner, id, domain.ModalityImage)
	if errors.Is(err, ErrNotFound) || err == nil && ok {
		return string(id), true, nil
	}
	if err != nil {
		return "", false, err
	}
	name := string(id)
	if entries, err := s.List(ctx, owner); err == nil {
		if e := FindModel(entries, name); e != nil {
			name = e.Name
		}
	}
	return name, false, nil
}

// Accepts reports whether the model takes input of modality md; a model
// with no declared input takes image (old SupportsModality).
func (s *Catalog) Accepts(ctx context.Context, owner kernel.OwnerID, id domain.ModelID, md domain.Modality) (bool, error) {
	m, err := s.models.GetVisible(ctx, owner, id)
	if err != nil {
		return false, err
	}
	return m.Capabilities().Accepts(md), nil
}
