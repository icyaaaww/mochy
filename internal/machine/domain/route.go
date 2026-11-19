package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// RouteKind is fixed on a Call when it is created.
type RouteKind uint8

const (
	// RouteLocal: this process holds the connection and sends directly.
	RouteLocal RouteKind = iota + 1
	// RouteRemote: the Call row is queued for the holding process.
	RouteRemote
)

// Route is where a new call goes. Wait is a Remote route while the
// connection is in Grace: the row waits for the daemon to reconnect, until
// GraceUntil.
type Route struct {
	Kind       RouteKind
	Epoch      Epoch
	Wait       bool
	GraceUntil time.Time
}

// RouteCall routes by the connection's state: Connected and held by this
// process at hv.Epoch (heldHere) is Local, Connected elsewhere is Remote,
// Grace is Wait, Offline fails.
func RouteCall(m *Machine, hv HolderView, heldHere bool) (Route, error) {
	if m.Revoked() || hv.State == StateRevoked {
		return Route{}, ErrMachineRevoked
	}
	switch hv.State {
	case StateConnected:
		if heldHere {
			return Route{Kind: RouteLocal, Epoch: hv.Epoch}, nil
		}
		return Route{Kind: RouteRemote, Epoch: hv.Epoch}, nil
	case StateGrace:
		return Route{Kind: RouteRemote, Epoch: hv.Epoch, Wait: true, GraceUntil: hv.GraceUntil}, nil
	}
	return Route{}, ErrMachineOffline
}

// Presence is what users see: only Connected is Online.
type Presence uint8

const (
	PresenceOnline Presence = iota + 1
	PresenceReconnecting
	PresenceOffline
	PresenceRevoked
)

// StatusView is a machine as listed to its owner.
type StatusView struct {
	ID              kernel.MachineID
	Owner           kernel.OwnerID
	Name            string
	Origin          Origin
	Fingerprint     Fingerprint
	Meta            Metadata
	Capabilities    Capabilities
	ProtocolVersion ProtocolVersion
	Presence        Presence
	GraceUntil      time.Time
	CreatedAt       time.Time
	LastSeen        time.Time
}

func Status(m *Machine, hv HolderView) StatusView {
	v := StatusView{
		ID: m.id, Owner: m.owner, Name: m.name, Origin: m.origin, Fingerprint: m.fp,
		Meta: m.meta, Capabilities: m.caps, ProtocolVersion: m.proto, CreatedAt: m.createdAt, LastSeen: m.lastSeen,
	}
	switch {
	case m.Revoked() || hv.State == StateRevoked:
		v.Presence = PresenceRevoked
	case hv.State == StateConnected:
		v.Presence = PresenceOnline
	case hv.State == StateGrace:
		v.Presence, v.GraceUntil = PresenceReconnecting, hv.GraceUntil
	default:
		v.Presence = PresenceOffline
	}
	return v
}
