package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Snapshots are the stored form of each aggregate; data adapters read and
// write them, and Restore* rebuild the aggregate without re-running commands.

type PairingSnapshot struct {
	ID          PairingID
	PublicKey   PublicKey
	Fingerprint Fingerprint
	Meta        Metadata
	Code        PairingCode
	Token       TokenDigest
	State       PairingState
	ExpiresAt   time.Time
	Owner       kernel.OwnerID
	Approver    string
	Name        string
	Via         PairVia
}

func (p *Pairing) Snapshot() PairingSnapshot {
	return PairingSnapshot{
		ID: p.id, PublicKey: p.pub, Fingerprint: p.fp, Meta: p.meta, Code: p.code, Token: p.token, State: p.state,
		ExpiresAt: p.expiresAt, Owner: p.owner, Approver: p.approver, Name: p.name, Via: p.via,
	}
}

func RestorePairing(s PairingSnapshot) *Pairing {
	return &Pairing{
		id: s.ID, pub: s.PublicKey, fp: s.Fingerprint, meta: s.Meta, code: s.Code, token: s.Token, state: s.State,
		expiresAt: s.ExpiresAt, owner: s.Owner, approver: s.Approver, name: s.Name, via: s.Via,
	}
}

type MachineSnapshot struct {
	ID              kernel.MachineID
	Owner           kernel.OwnerID
	Origin          Origin
	PublicKey       PublicKey
	Fingerprint     Fingerprint
	Install         InstallID
	Name            string
	Meta            Metadata
	Capabilities    Capabilities
	ProtocolVersion ProtocolVersion
	RevokedAt       time.Time
	CreatedAt       time.Time
	LastSeen        time.Time
	HoldingEnded    HoldingEnd
}

func (m *Machine) Snapshot() MachineSnapshot {
	return MachineSnapshot{
		ID: m.id, Owner: m.owner, Origin: m.origin, PublicKey: m.pub, Fingerprint: m.fp,
		Install: m.install, Name: m.name, Meta: m.meta, Capabilities: m.caps,
		ProtocolVersion: m.proto, RevokedAt: m.revokedAt, CreatedAt: m.createdAt, LastSeen: m.lastSeen,
		HoldingEnded: m.ended,
	}
}

func RestoreMachine(s MachineSnapshot) *Machine {
	return &Machine{
		id: s.ID, owner: s.Owner, origin: s.Origin, pub: s.PublicKey, fp: s.Fingerprint,
		install: s.Install, name: s.Name, meta: s.Meta, caps: s.Capabilities,
		proto: s.ProtocolVersion, revokedAt: s.RevokedAt, createdAt: s.CreatedAt, lastSeen: s.LastSeen,
		ended: s.HoldingEnded,
	}
}

type CallSnapshot struct {
	ID            CallID
	Machine       kernel.MachineID
	Route         RouteKind
	Op            Op
	Caller        kernel.LeaseRef
	Sealed        SealedHeaders
	Deadline      time.Time
	State         CallState
	DispatchEpoch Epoch
	Dispatched    bool
	BaseOffset    kernel.Seq
	BaseSet       bool
	BodyHead      kernel.Seq
	BodyBytes     int64
	BodyEnded     bool
	Outcome       Outcome
	EndedAt       time.Time
	Durable       bool
}

func (c *Call) Snapshot() CallSnapshot {
	return CallSnapshot{
		ID: c.id, Machine: c.machine, Route: c.route, Op: c.op, Caller: c.caller, Sealed: c.sealed,
		Deadline: c.deadline, State: c.state, DispatchEpoch: c.dispEpoch,
		Dispatched: c.dispatched, BaseOffset: c.base, BaseSet: c.baseSet, BodyHead: c.bodyHead, BodyBytes: c.bodyBytes,
		BodyEnded: c.bodyEnded, Outcome: c.outcome, EndedAt: c.endedAt, Durable: c.durable,
	}
}

func RestoreCall(s CallSnapshot) *Call {
	return &Call{
		id: s.ID, machine: s.Machine, route: s.Route, op: s.Op, caller: s.Caller, sealed: s.Sealed,
		deadline: s.Deadline, state: s.State, dispEpoch: s.DispatchEpoch,
		dispatched: s.Dispatched, base: s.BaseOffset, baseSet: s.BaseSet, bodyHead: s.BodyHead, bodyBytes: s.BodyBytes,
		bodyEnded: s.BodyEnded, outcome: s.Outcome, endedAt: s.EndedAt, durable: s.Durable,
	}
}
