package models

import (
	"context"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

type storeChannels struct {
	channels
	s *store
}

func (c storeChannels) List(context.Context, domain.Scope) ([]modelapp.ChannelView, error) {
	return []modelapp.ChannelView{c.s.view()}, nil
}

func (c storeChannels) Update(_ context.Context, in modelapp.UpdateChannelInput) (modelapp.ChannelView, error) {
	return c.s.channelFn(func(ch *domain.Channel) error {
		if e := in.Endpoint; e != nil {
			if err := ch.SetEndpoint(e.BaseURL, e.Format, e.Params); err != nil {
				return err
			}
		}
		if in.Location != nil {
			if err := ch.SetLocation(*in.Location); err != nil {
				return err
			}
		}
		if in.Name != nil {
			if err := ch.Rename(*in.Name); err != nil {
				return err
			}
		}
		if in.Formats != nil {
			if err := ch.SetFormats(in.Formats); err != nil {
				return err
			}
		}
		if in.Endpoints != nil {
			if err := ch.SetEndpoints(*in.Endpoints); err != nil {
				return err
			}
		}
		if in.RoutingOverrides != nil {
			if err := ch.SetRoutingOverrides(*in.RoutingOverrides); err != nil {
				return err
			}
		}
		if in.InlineImages != nil {
			if err := ch.SetInlineImages(*in.InlineImages); err != nil {
				return err
			}
		}
		if in.Enabled != nil {
			var err error
			if *in.Enabled {
				err = ch.Enable()
			} else {
				err = ch.Disable()
			}
			if err != nil {
				return err
			}
		}
		switch {
		case in.ClearKey:
			return ch.ClearKey()
		case in.Key != nil:
			plain := in.Key.Plain.Reveal()
			if plain == "" {
				return domain.ErrInvalidCredential
			}
			return ch.RotateKey(domain.Credential{
				Ref:  domain.CredentialRef{Kind: domain.RefSealed, KeyID: "k1", Payload: []byte(plain)},
				Hint: domain.KeyHint(plain),
			})
		}
		return nil
	})
}

func (c storeChannels) Delete(context.Context, domain.Scope, domain.ChannelID, int) error {
	_, err := c.s.channelFn(func(*domain.Channel) error { return nil })
	return err
}

func (c storeChannels) AddUnlinked(_ context.Context, _ domain.Scope, _ domain.ChannelID, _ int,
	b domain.UnlinkedBinding) (modelapp.ChannelView, error) {
	return c.s.channelFn(func(ch *domain.Channel) error { return ch.AddUnlinked(b) })
}

func (c storeChannels) SetUnlinkedFormats(_ context.Context, _ domain.Scope, _ domain.ChannelID, _ int,
	up string, fs domain.FormatSet) (modelapp.ChannelView, error) {
	return c.s.channelFn(func(ch *domain.Channel) error { return ch.SetUnlinkedFormats(up, fs) })
}

func (c storeChannels) RemoveUnlinked(_ context.Context, _ domain.Scope, _ domain.ChannelID, _ int,
	up string) (modelapp.ChannelView, error) {
	return c.s.channelFn(func(ch *domain.Channel) error { return ch.RemoveUnlinked(up) })
}

type storeCatalog struct {
	catalog
	s *store
}

func (c storeCatalog) List(context.Context, kernel.OwnerID) ([]modelapp.ModelEntry, error) {
	var out []modelapp.ModelEntry
	for _, k := range c.s.keys {
		m := c.s.models[k]
		out = append(out, modelapp.ModelEntry{ID: m.ID(), Key: k, Scope: m.Scope(), Name: m.Name()})
	}
	return out, nil
}

func (c storeCatalog) UpdateModel(_ context.Context, in modelapp.UpdateModelInput) (modelapp.ModelView, error) {
	return c.s.modelFn(in.ID, func(m *domain.CatalogModel) error {
		if in.Name != nil {
			m.Rename(*in.Name)
		}
		return nil
	})
}

func (c storeCatalog) Delete(_ context.Context, _ domain.Scope, id domain.ModelID, _ int) error {
	_, err := c.s.modelFn(id, func(*domain.CatalogModel) error { return nil })
	return err
}

func (c storeCatalog) BindUpstream(_ context.Context, _ domain.Scope, id domain.ModelID, _ int,
	b domain.ModelBinding) (modelapp.ModelView, error) {
	return c.s.modelFn(id, func(m *domain.CatalogModel) error {
		return m.Bind(b, c.s.ch.Scope(), c.s.ch.Formats()...)
	})
}

func (c storeCatalog) UnbindUpstream(_ context.Context, _ domain.Scope, id domain.ModelID, _ int,
	ref domain.BindingRef) (modelapp.ModelView, error) {
	return c.s.modelFn(id, func(m *domain.CatalogModel) error { return m.UnbindUpstream(ref) })
}

func (c storeCatalog) SetBindingFormats(_ context.Context, _ domain.Scope, id domain.ModelID, _ int,
	ref domain.BindingRef, fs []domain.Format) (modelapp.ModelView, error) {
	set, err := domain.NewFormatSet(fs)
	if err != nil {
		return modelapp.ModelView{}, err
	}
	return c.s.modelFn(id, func(m *domain.CatalogModel) error {
		return m.SetBindingFormats(ref, set, c.s.ch.Formats()...)
	})
}

type storeSettings struct {
	settings
	s *store
}

func (c storeSettings) ModelByKey(_ context.Context, _ kernel.OwnerID, key string) (modelapp.ModelView, error) {
	m, ok := c.s.models[key]
	if !ok {
		return modelapp.ModelView{}, modelapp.ErrNotFound
	}
	return modelView(m), nil
}

func (c storeSettings) ChannelByKey(_ context.Context, _ kernel.OwnerID, key string) (modelapp.ChannelView, error) {
	if key != c.s.ch.ClientKey() {
		return modelapp.ChannelView{}, modelapp.ErrNotFound
	}
	return c.s.view(), nil
}

func (c storeSettings) ChannelOrder(context.Context, kernel.OwnerID) ([]string, error) {
	return []string{c.s.ch.ClientKey()}, nil
}

func (c storeSettings) RoutingPolicy(context.Context, kernel.OwnerID) (domain.RoutingPolicy, error) {
	return domain.ApplyRoutingOverrides(domain.DefaultRoutingPolicy(), c.s.routingPolicy), nil
}

func (c storeSettings) UpdateRoutingPolicy(_ context.Context, _ kernel.OwnerID, patch domain.RoutingOverrides) (domain.RoutingPolicy, error) {
	next, err := domain.MergeUserRoutingOverrides(c.s.routingPolicy, patch)
	if err != nil {
		return domain.RoutingPolicy{}, err
	}
	c.s.routingPolicy = next
	return domain.ApplyRoutingOverrides(domain.DefaultRoutingPolicy(), next), nil
}
