package domain

import (
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"strings"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ChannelID and ModelID are opaque IDs minted by app. Their string forms are
// the ChannelID and CatalogModelID of usage and egress.Attempt.
type (
	ChannelID string
	ModelID   string
)

// Scope is Owner(o) or System. The zero Scope is invalid.
type Scope struct {
	owner  kernel.OwnerID
	system bool
}

func OwnerScope(o kernel.OwnerID) Scope { return Scope{owner: o} }

func SystemScope() Scope { return Scope{system: true} }

func (s Scope) IsSystem() bool { return s.system }

// Owner is the owner of an Owner scope; "" for System.
func (s Scope) Owner() kernel.OwnerID { return s.owner }

func (s Scope) Valid() bool { return s.system != (s.owner != "") }

// VisibleTo reports whether owner may see rows of this scope.
func (s Scope) VisibleTo(owner kernel.OwnerID) bool { return s.system || s.owner == owner }

func (s Scope) String() string {
	if s.system {
		return "system"
	}
	return "owner:" + string(s.owner)
}

// ParseClientKey checks a client key: the id the old frontend addresses a
// channel or catalog model by, unique per owner ('gpt-4', 'prov-1', ids
// with '/'). Any non-empty id, as the old handlers took, but for control
// characters, which break the URLs and logs the id goes into.
func ParseClientKey(k string) (string, error) {
	if k == "" || strings.ContainsFunc(k, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", fmt.Errorf("%w: %q", ErrInvalidClientKey, k)
	}
	return k, nil
}

// ParseBaseURL normalizes an upstream root: absolute http(s), a host, no
// query, fragment or userinfo, no trailing slash. A blank value is "", the
// SDK default. An IP literal must not be link-local, where cloud metadata
// lives; loopback and private addresses are allowed for local models.
func ParseBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("%w: %q", ErrInvalidBaseURL, raw)
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		ip = ip.Unmap()
		if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return "", fmt.Errorf("%w: link-local address %s", ErrInvalidBaseURL, ip)
		}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = ""
	return u.String(), nil
}

// Location is a send location: where a channel's requests leave from, and
// the machine, set only for egressdomain.LocationMachine; a machine
// location without one is Unbound.
type Location struct {
	Kind    egressdomain.Location
	Machine kernel.MachineID
}

// Unbound reports a machine location whose computer is not chosen (an
// imported channel whose pairing was not): nothing can send from
// it, so routing skips it until a computer is chosen.
func (l Location) Unbound() bool { return l.Kind == egressdomain.LocationMachine && l.Machine == "" }

func (l Location) validate() error {
	switch l.Kind {
	case egressdomain.LocationServer, egressdomain.LocationBrowser:
		if l.Machine != "" {
			return ErrMachineRequired
		}
	case egressdomain.LocationMachine:
	default:
		return fmt.Errorf("%w: %q", ErrInvalidLocation, l.Kind)
	}
	return nil
}

// DialectParams are channel-specific settings a protocol row sends as they
// are, each a top-level field of the request.
type DialectParams map[string]string

func (p DialectParams) clone() DialectParams { return maps.Clone(p) }

// RefKind is the kind of a stored credential reference.
type RefKind string

const (
	RefSealed RefKind = "sealed"
	RefEnv    RefKind = "env"
	// RefNone is a channel without a key; resolution skips it.
	RefNone RefKind = "none"
	// RefDeploy names a channel of the deployment configuration, whose
	// key is read from that configuration at call time and never stored.
	RefDeploy RefKind = "deploy"
)

// DeployCredential refers to the key of the deployment channel with
// client key id.
func DeployCredential(id string) Credential {
	return Credential{Ref: CredentialRef{Kind: RefDeploy, Payload: []byte(id)}}
}

// NoCredential is the credential of a channel without a key.
func NoCredential() Credential { return Credential{Ref: CredentialRef{Kind: RefNone}} }

// CredentialRef is the credential reference stored on a channel row. It is
// opaque to the domain: Payload is ciphertext for sealed, the variable
// name for env and the deployment channel's client key for deploy; KeyID is the root-key fingerprint of a sealed ref.
type CredentialRef struct {
	Kind    RefKind
	KeyID   string
	Payload []byte
}

// Binding is the AEAD associated data of a sealed credential, derived only
// by Channel.CredBinding. Owner is "" for system channels.
type Binding struct {
	ChannelID ChannelID
	Owner     kernel.OwnerID
}

// Credential is a reference plus its display hint, set together.
type Credential struct {
	Ref  CredentialRef
	Hint string
}

// KeyHint is the last 4 characters of a key, the only part ever shown.
func KeyHint(plain string) string {
	r := []rune(plain)
	if len(r) <= 4 {
		return ""
	}
	return string(r[len(r)-4:])
}

func (c Credential) validate(s Scope) error {
	switch c.Ref.Kind {
	case RefSealed:
		if len(c.Ref.Payload) == 0 || c.Ref.KeyID == "" {
			return ErrInvalidCredential
		}
	case RefNone:
		if len(c.Ref.Payload) != 0 || c.Ref.KeyID != "" || c.Hint != "" {
			return ErrInvalidCredential
		}
	case RefEnv:
		if len(c.Ref.Payload) == 0 {
			return ErrInvalidCredential
		}
		if !s.IsSystem() {
			return ErrEnvKeyScope
		}
	case RefDeploy:
		if len(c.Ref.Payload) == 0 || c.Ref.KeyID != "" || c.Hint != "" {
			return ErrInvalidCredential
		}
	default:
		return fmt.Errorf("%w: kind %q", ErrInvalidCredential, c.Ref.Kind)
	}
	return nil
}
