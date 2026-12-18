package domain

import (
	"fmt"
	"slices"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
)

// ChannelState is Enabled, Disabled or the terminal Deleted.
type ChannelState string

const (
	StateEnabled  ChannelState = "enabled"
	StateDisabled ChannelState = "disabled"
	StateDeleted  ChannelState = "deleted"
)

// Channel is an upstream endpoint with its credential and send location.
// Version is the stored version the next Save compares against; a
// repository calls MarkSaved after a successful Save.
type Channel struct {
	id                  ChannelID
	scope               Scope
	clientKey           string
	name                string
	baseURL             string
	format              Format
	formats             []Format
	inline              bool
	params              DialectParams
	endpoints           Endpoints
	routing             RoutingOverrides
	balanceAdapter      string
	balanceAdapterDirty bool
	unlinked            []UnlinkedBinding
	loc                 Location
	cred                Credential
	state               ChannelState
	version             int
	events              []Event
}

// NewChannel validates every invariant; id is minted by app.
func NewChannel(id ChannelID, scope Scope, name, baseURL string, f Format, loc Location,
	cred Credential, params DialectParams) (*Channel, error) {
	if !scope.Valid() {
		return nil, ErrInvalidScope
	}
	c := &Channel{id: id, scope: scope, clientKey: string(id), name: name, state: StateEnabled}
	if err := c.setEndpoint(baseURL, f, params); err != nil {
		return nil, err
	}
	if err := c.setLocation(loc); err != nil {
		return nil, err
	}
	if err := cred.validate(scope); err != nil {
		return nil, err
	}
	c.cred = cred
	c.record(func(e ChannelEvent) Event { return ChannelCreated{e} })
	return c, nil
}

func (c *Channel) setEndpoint(baseURL string, f Format, params DialectParams) error {
	u, err := ParseBaseURL(baseURL)
	if err != nil {
		return err
	}
	if _, err := ParseFormat(string(f)); err != nil {
		return err
	}
	// A new primary format takes the old one's place in the list.
	if i := slices.Index(c.formats, c.format); !slices.Contains(c.formats, f) && i >= 0 {
		c.formats[i] = f
	} else if !slices.Contains(c.formats, f) {
		c.formats = append([]Format{f}, c.formats...)
	}
	if c.baseURL != "" && u != c.baseURL {
		c.balanceAdapter = ""
		c.balanceAdapterDirty = true
	}
	c.baseURL, c.format, c.params = u, f, params.clone()
	return nil
}

// SetFormats sets the formats the channel lists, in preference order. They
// are distinct storable formats, at least one; the primary format becomes
// the first servable one when it is no longer listed, and stays when none
// is servable (routing then skips the channel as SkipFormat).
func (c *Channel) SetFormats(fs []Format) error {
	if err := c.live(); err != nil {
		return err
	}
	primary := ""
	for i, f := range fs {
		if _, err := ParseStoredFormat(string(f)); err != nil {
			return err
		}
		if slices.Contains(fs[:i], f) {
			return fmt.Errorf("%w: duplicate %q", ErrInvalidFormats, f)
		}
		if primary == "" && Servable(f) {
			primary = string(f)
		}
	}
	if len(fs) == 0 {
		return ErrInvalidFormats
	}
	c.formats = slices.Clone(fs)
	if primary != "" && !slices.Contains(fs, c.format) {
		c.format = Format(primary)
	}
	for i := range c.unlinked {
		c.unlinked[i].Formats = NarrowFormats(c.unlinked[i].Formats, fs)
	}
	c.endpoints = c.endpoints.prune(fs)
	c.record(func(e ChannelEvent) Event { return FormatsSet{e, slices.Clone(fs)} })
	return nil
}

// SetEndpoints replaces the per-format endpoints, checked against the
// formats the channel lists; nil or empty clears them. On error nothing
// changes.
func (c *Channel) SetEndpoints(e Endpoints) error {
	if err := c.live(); err != nil {
		return err
	}
	if err := c.deployFixed(len(e) > 0); err != nil {
		return err
	}
	if err := e.validate(c.formats); err != nil {
		return err
	}
	c.endpoints = e.clone()
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// Endpoints is the per-format endpoints, never nil.
func (c *Channel) Endpoints() Endpoints {
	if c.endpoints == nil {
		return Endpoints{}
	}
	return c.endpoints.clone()
}

// Address is where the channel sends format f (old Provider.Address): the
// base URL the SDK appends f's path to and, for a full endpoint, the
// address that replaces the SDK's whole URL.
func (c *Channel) Address(f Format) (baseURL, full string) {
	e, ok := c.endpoints[f]
	switch {
	case !ok:
		return c.baseURL, ""
	case e.Mode == EndpointFull:
		return c.baseURL, e.URL
	}
	u, _ := ParseBaseURL(e.URL) // checked by SetEndpoints
	return u, ""
}

// SetClientKey sets the per-owner key the old frontend addresses the
// channel by; uniqueness is the repository's.
func (c *Channel) SetClientKey(k string) error {
	if err := c.live(); err != nil {
		return err
	}
	k, err := ParseClientKey(k)
	if err != nil {
		return err
	}
	c.clientKey = k
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// Rename changes only the display name; bindings name the channel by id.
func (c *Channel) Rename(name string) error {
	if err := c.live(); err != nil {
		return err
	}
	c.name = name
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// SetInlineImages makes calls send images as inline data even when the
// upstream could fetch URLs.
func (c *Channel) SetInlineImages(on bool) error {
	if err := c.live(); err != nil {
		return err
	}
	c.inline = on
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// SetRoutingOverrides replaces the channel's per-channel routing policy
// overrides. An empty value clears all overrides so the channel inherits the
// owner's defaults. On error nothing changes.
func (c *Channel) SetRoutingOverrides(ov RoutingOverrides) error {
	if err := c.live(); err != nil {
		return err
	}
	if err := ValidateRoutingOverrides(ov); err != nil {
		return err
	}
	c.routing = ov.clone()
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// SetBalanceAdapter pins the balance adapter for a custom channel, or clears
// it with "" so the next read detects again.
func (c *Channel) SetBalanceAdapter(a string) error {
	if err := c.live(); err != nil {
		return err
	}
	v, err := ParseBalanceAdapter(a)
	if err != nil {
		return err
	}
	c.balanceAdapter = v
	c.balanceAdapterDirty = true
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

// ClearKey removes the key; resolution skips the channel until a key is
// set again.
func (c *Channel) ClearKey() error {
	if err := c.live(); err != nil {
		return err
	}
	c.cred = NoCredential()
	c.balanceAdapter = ""
	c.balanceAdapterDirty = true
	c.record(func(e ChannelEvent) Event { return ChannelKeyRotated{e} })
	return nil
}

// HasKey reports whether the channel holds a key.
func (c *Channel) HasKey() bool { return c.cred.Ref.Kind != RefNone }

func (c *Channel) setLocation(loc Location) error {
	if err := loc.validate(); err != nil {
		return err
	}
	if c.scope.IsSystem() && loc.Kind != egressdomain.LocationServer {
		return ErrSystemLocation
	}
	c.loc = loc
	return nil
}

// deployFixed refuses a change of where a deployment channel sends: its
// key is the deployment's, so it may reach only the configured address.
func (c *Channel) deployFixed(changed bool) error {
	if changed && c.cred.Ref.Kind == RefDeploy {
		return ErrDeployAddress
	}
	return nil
}

func (c *Channel) live() error {
	if c.state == StateDeleted {
		return ErrChannelDeleted
	}
	return nil
}

func (c *Channel) SetEndpoint(baseURL string, f Format, params DialectParams) error {
	if err := c.live(); err != nil {
		return err
	}
	if u, err := ParseBaseURL(baseURL); err == nil {
		if err := c.deployFixed(u != c.baseURL); err != nil {
			return err
		}
	}
	if err := c.setEndpoint(baseURL, f, params); err != nil {
		return err
	}
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

func (c *Channel) SetLocation(loc Location) error {
	if err := c.live(); err != nil {
		return err
	}
	if err := c.deployFixed(loc != c.loc); err != nil {
		return err
	}
	changed := loc != c.loc
	if err := c.setLocation(loc); err != nil {
		return err
	}
	if changed {
		c.balanceAdapter = ""
		c.balanceAdapterDirty = true
	}
	c.record(func(e ChannelEvent) Event { return ChannelUpdated{e} })
	return nil
}

func (c *Channel) RotateKey(cred Credential) error {
	if err := c.live(); err != nil {
		return err
	}
	if err := cred.validate(c.scope); err != nil {
		return err
	}
	c.cred = cred
	c.balanceAdapter = ""
	c.balanceAdapterDirty = true
	c.record(func(e ChannelEvent) Event { return ChannelKeyRotated{e} })
	return nil
}

func (c *Channel) Enable() error  { return c.setState(StateEnabled) }
func (c *Channel) Disable() error { return c.setState(StateDisabled) }

func (c *Channel) setState(s ChannelState) error {
	if err := c.live(); err != nil {
		return err
	}
	if c.state == s {
		return nil
	}
	c.state = s
	c.record(func(e ChannelEvent) Event { return ChannelStateChanged{e, s} })
	return nil
}

// Delete is terminal and idempotent. The repository removes the bindings
// that reference the channel with its row; pins stay and resolution skips
// them.
func (c *Channel) Delete() {
	if c.state == StateDeleted {
		return
	}
	c.state = StateDeleted
	c.record(func(e ChannelEvent) Event { return ChannelDeleted{e} })
}

// CredBinding is the only source of a credential Binding.
func (c *Channel) CredBinding() Binding {
	return Binding{ChannelID: c.id, Owner: c.scope.Owner()}
}

func (c *Channel) record(mk func(ChannelEvent) Event) {
	c.events = append(c.events, mk(ChannelEvent{Channel: c.id, Scope: c.scope, Version: c.version + 1}))
}
