package models

import (
	"fmt"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// store is one owner's channel and catalog in memory, behind the three
// ports the provider and binding routes call; the domain aggregates keep
// the rules, the store only holds them.
type store struct {
	ch            *domain.Channel
	models        map[string]*domain.CatalogModel
	keys          []string // model keys in catalog order
	routingPolicy domain.RoutingOverrides
	// conflicts is how many writes lose their CAS to a concurrent writer
	// before one goes through; onConflict runs when a write loses its CAS.
	conflicts  int
	onConflict func()
}

// lost reports a write losing its CAS, as a concurrent writer that moved
// the version first would make it.
func (s *store) lost() error {
	if s.conflicts == 0 {
		return nil
	}
	s.conflicts--
	if s.onConflict != nil {
		s.onConflict()
	}
	return fmt.Errorf("%w: concurrent writer", modelapp.ErrConflict)
}

func newStore(t *testing.T) *store {
	t.Helper()
	c, err := domain.NewChannel("ch_p", domain.OwnerScope("alice"), "p", "https://p.test/v1", domain.FormatOpenAI,
		domain.Location{Kind: egressdomain.LocationServer}, domain.NoCredential(), nil)
	if err == nil {
		err = c.SetClientKey("p")
	}
	if err == nil {
		err = c.SetFormats([]domain.Format{domain.FormatOpenAI, domain.FormatAnthropic})
	}
	if err != nil {
		t.Fatal(err)
	}
	s := &store{ch: c, models: map[string]*domain.CatalogModel{}}
	caps := domain.Capabilities{Limits: domain.Limits{ContextWindow: 10, MaxOutput: 1}}
	for _, key := range []string{"m", "plain"} {
		m, err := domain.NewCatalogModel(domain.ModelID("mdl_"+key), domain.OwnerScope("alice"), key, caps)
		if err == nil {
			err = m.SetClientKey(key)
		}
		if err != nil {
			t.Fatal(err)
		}
		s.models[key], s.keys = m, append(s.keys, key)
	}
	return s
}

func (s *store) view() modelapp.ChannelView {
	c := s.ch
	return modelapp.ChannelView{ID: c.ID(), Key: c.ClientKey(), Scope: c.Scope(), Name: c.Name(), BaseURL: c.BaseURL(),
		Format: c.Format(), Formats: c.Formats(), InlineImages: c.InlineImages(), HasKey: c.HasKey(),
		Location: c.Location(), KeyKind: c.Ref().Kind, KeyHint: c.KeyHint(), State: c.State(),
		Endpoints: c.Endpoints(), RoutingOverrides: c.RoutingOverrides(), Unlinked: c.Unlinked(), Version: c.Version()}
}

func modelView(m *domain.CatalogModel) modelapp.ModelView {
	return modelapp.ModelView{ID: m.ID(), Key: m.ClientKey(), Scope: m.Scope(), Name: m.Name(),
		Bindings: m.Bindings(), Caps: m.Capabilities(), Version: m.Version()}
}

// channelFn applies fn to a copy of the channel as one atomic save would.
func (s *store) channelFn(fn func(*domain.Channel) error) (modelapp.ChannelView, error) {
	if err := s.lost(); err != nil {
		return modelapp.ChannelView{}, err
	}
	cp := domain.RestoreChannel(s.ch.Snapshot())
	if err := fn(cp); err != nil {
		return modelapp.ChannelView{}, err
	}
	cp.MarkSaved()
	s.ch = cp
	return s.view(), nil
}

func (s *store) modelFn(id domain.ModelID, fn func(*domain.CatalogModel) error) (modelapp.ModelView, error) {
	if err := s.lost(); err != nil {
		return modelapp.ModelView{}, err
	}
	for k, m := range s.models {
		if m.ID() == id {
			cp := domain.RestoreCatalogModel(m.Snapshot())
			if err := fn(cp); err != nil {
				return modelapp.ModelView{}, err
			}
			cp.MarkSaved()
			s.models[k] = cp
			return modelView(cp), nil
		}
	}
	return modelapp.ModelView{}, modelapp.ErrNotFound
}
