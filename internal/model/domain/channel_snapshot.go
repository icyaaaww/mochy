package domain

import "slices"

// ChannelSnapshot is the stored form of a Channel.
type ChannelSnapshot struct {
	ID        ChannelID
	Scope     Scope
	ClientKey string
	Name      string
	BaseURL   string
	Format    Format
	// Formats is the listed formats; nil restores as [Format].
	Formats        []Format
	InlineImages   bool
	Params         DialectParams
	Endpoints      Endpoints
	Routing        RoutingOverrides
	BalanceAdapter string
	// Unlinked is sorted by upstream.
	Unlinked []UnlinkedBinding
	Location Location
	Cred     Credential
	State    ChannelState
	Version  int
}

// RestoreChannel rebuilds a stored channel without re-running invariants
// or recording events.
func RestoreChannel(s ChannelSnapshot) *Channel {
	fs := slices.Clone(s.Formats)
	if len(fs) == 0 {
		fs = []Format{s.Format}
	}
	key := s.ClientKey
	if key == "" {
		key = string(s.ID)
	}
	return &Channel{id: s.ID, scope: s.Scope, clientKey: key, name: s.Name, baseURL: s.BaseURL,
		format: s.Format, formats: fs, inline: s.InlineImages, params: s.Params.clone(), endpoints: s.Endpoints.clone(),
		routing: s.Routing.clone(), balanceAdapter: s.BalanceAdapter, unlinked: slices.Clone(s.Unlinked), loc: s.Location,
		cred: s.Cred, state: s.State, version: s.Version}
}

func (c *Channel) Snapshot() ChannelSnapshot {
	return ChannelSnapshot{ID: c.id, Scope: c.scope, ClientKey: c.clientKey, Name: c.name, BaseURL: c.baseURL,
		Format: c.format, Formats: slices.Clone(c.formats), InlineImages: c.inline, Params: c.params.clone(),
		Endpoints: c.Endpoints(), Routing: c.routing.clone(), BalanceAdapter: c.balanceAdapter, Unlinked: slices.Clone(c.unlinked), Location: c.loc, Cred: c.cred, State: c.state, Version: c.version}
}

func (c *Channel) ID() ChannelID                      { return c.id }
func (c *Channel) Scope() Scope                       { return c.scope }
func (c *Channel) Name() string                       { return c.name }
func (c *Channel) BaseURL() string                    { return c.baseURL }
func (c *Channel) Format() Format                     { return c.format }
func (c *Channel) Formats() []Format                  { return slices.Clone(c.formats) }
func (c *Channel) InlineImages() bool                 { return c.inline }
func (c *Channel) ClientKey() string                  { return c.clientKey }
func (c *Channel) Params() DialectParams              { return c.params.clone() }
func (c *Channel) RoutingOverrides() RoutingOverrides { return c.routing.clone() }
func (c *Channel) BalanceAdapter() string             { return c.balanceAdapter }
func (c *Channel) BalanceAdapterDirty() bool          { return c.balanceAdapterDirty }
func (c *Channel) Location() Location                 { return c.loc }
func (c *Channel) Ref() CredentialRef                 { return c.cred.Ref }
func (c *Channel) KeyHint() string                    { return c.cred.Hint }
func (c *Channel) State() ChannelState                { return c.state }
func (c *Channel) Version() int                       { return c.version }

// Events returns the events recorded since construction or restore.
func (c *Channel) Events() []Event { return c.events }

// MarkSaved advances Version after the repository stored version+1.
func (c *Channel) MarkSaved() {
	c.version++
	c.events = nil
	c.balanceAdapterDirty = false
}
