package domain

import (
	"fmt"
	"slices"
)

// BindingRef names one binding: a channel under one upstream name.
type BindingRef struct {
	Channel  ChannelID
	Upstream string
}

func (b ModelBinding) Ref() BindingRef { return BindingRef{Channel: b.Channel, Upstream: b.Upstream} }

// Priority is a model's own channel order. When Enabled, the listed
// bindings go first in list order and the rest follow the owner's global
// channel order; entries naming no binding are skipped at resolution.
type Priority struct {
	Enabled bool
	Order   []BindingRef
}

// Configured reports whether the user ever set a priority, which keeps a
// model through a catalog reset.
func (p Priority) Configured() bool { return p.Enabled || len(p.Order) > 0 }

func (p Priority) clone() Priority {
	p.Order = slices.Clone(p.Order)
	return p
}

// Rename sets the display name, any text, empty too: the old update
// assigned what it was given (model_handler.go:180-182), as Channel.Rename
// does; only the old create required a name.
func (m *CatalogModel) Rename(name string) {
	m.name = name
	m.record()
}

// SetDescription sets the display text the old catalog showed; "" clears it.
func (m *CatalogModel) SetDescription(d string) {
	m.desc = d
	m.record()
}

// SetContextWindow sets the displayed context window in tokens; 0 clears
// it. It is display only: limits stay in Capabilities.
func (m *CatalogModel) SetContextWindow(n int) error {
	if n < 0 {
		return fmt.Errorf("%w: %d", ErrInvalidWindow, n)
	}
	m.window = n
	m.record()
	return nil
}

func (m *CatalogModel) SetPriority(p Priority) {
	m.priority = p.clone()
	m.record()
}

// SetClientKey sets the per-owner key the old frontend addresses the model
// by; uniqueness is the repository's.
func (m *CatalogModel) SetClientKey(k string) error {
	k, err := ParseClientKey(k)
	if err != nil {
		return err
	}
	m.clientKey = k
	m.record()
	return nil
}

// Routed reports whether the model carries routing a reset must keep:
// a binding or a configured priority.
func (m *CatalogModel) Routed() bool { return len(m.bindings) > 0 || m.priority.Configured() }

// CatalogModelSnapshot is the stored form of a CatalogModel.
type CatalogModelSnapshot struct {
	ID ModelID
	// ClientKey "" restores as the id.
	ClientKey     string
	Scope         Scope
	Name          string
	Description   string
	ContextWindow int
	Bindings      []ModelBinding
	Priority      Priority
	Caps          Capabilities
	Version       int
}

func RestoreCatalogModel(s CatalogModelSnapshot) *CatalogModel {
	key := s.ClientKey
	if key == "" {
		key = string(s.ID)
	}
	return &CatalogModel{id: s.ID, scope: s.Scope, clientKey: key, name: s.Name, desc: s.Description, window: s.ContextWindow,
		bindings: slices.Clone(s.Bindings), priority: s.Priority.clone(), caps: s.Caps.clone(), version: s.Version}
}

func (m *CatalogModel) Snapshot() CatalogModelSnapshot {
	return CatalogModelSnapshot{ID: m.id, ClientKey: m.clientKey, Scope: m.scope, Name: m.name,
		Description: m.desc, ContextWindow: m.window, Bindings: slices.Clone(m.bindings), Priority: m.priority.clone(),
		Caps: m.caps.clone(), Version: m.version}
}

func (m *CatalogModel) ID() ModelID              { return m.id }
func (m *CatalogModel) ClientKey() string        { return m.clientKey }
func (m *CatalogModel) Scope() Scope             { return m.scope }
func (m *CatalogModel) Name() string             { return m.name }
func (m *CatalogModel) Description() string      { return m.desc }
func (m *CatalogModel) ContextWindow() int       { return m.window }
func (m *CatalogModel) Bindings() []ModelBinding { return slices.Clone(m.bindings) }
func (m *CatalogModel) Priority() Priority       { return m.priority.clone() }
func (m *CatalogModel) Capabilities() Capabilities {
	return m.caps.clone()
}
func (m *CatalogModel) Version() int    { return m.version }
func (m *CatalogModel) Events() []Event { return m.events }

func (m *CatalogModel) MarkSaved() {
	m.version++
	m.events = nil
}
