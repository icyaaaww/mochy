package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

type PairingRequested struct {
	PairingID   PairingID
	Fingerprint Fingerprint
	ExpiresAt   time.Time
}

type MachinePaired struct {
	Owner       kernel.OwnerID
	MachineID   kernel.MachineID
	PublicKey   PublicKey
	Fingerprint Fingerprint
	Name        string
	Meta        Metadata
	At          time.Time
}

type MachineRenamed struct {
	MachineID kernel.MachineID
	Name      string
}

type MachineCapabilitiesChanged struct {
	MachineID       kernel.MachineID
	Capabilities    Capabilities
	ProtocolVersion ProtocolVersion
}

type MachineRevoked struct {
	Owner     kernel.OwnerID
	MachineID kernel.MachineID
	At        time.Time
}

type CallQueued struct {
	CallID    CallID
	MachineID kernel.MachineID
}

type CallDispatched struct {
	CallID CallID
	Epoch  Epoch
}

type CallCancelRequested struct {
	CallID CallID
	// Epoch is the holding the call was dispatched under.
	Epoch Epoch
}

type CallEnded struct {
	CallID        CallID
	Outcome       Outcome
	WasDispatched bool
}
