package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

type HolderState uint8

const (
	StateOffline HolderState = iota + 1
	StateConnected
	StateGrace
	StateRevoked
)

// Holding is the holder key machine/<id> as the store has it: Epoch is
// its gen (0: never taken), Held that a process holds it, Live that this
// process's liveness row has not expired. It is the only record of who
// holds a machine's connection.
type Holding struct {
	Epoch Epoch
	Held  bool
	Live  bool
}

// Connected reports a key held by a live process.
func (h Holding) Connected() bool { return h.Held && h.Live }

// HoldingEnd is when the holding of Epoch ended: its connection was let go,
// or its holder process was found dead. It only moves forward.
type HoldingEnd struct {
	Epoch Epoch
	At    time.Time
}

// HolderView is a machine's connection as View judges it at one moment.
// Status, RouteCall, Settle and Sweep take only this (D-machine-13).
type HolderView struct {
	Machine    kernel.MachineID
	State      HolderState
	Epoch      Epoch
	GraceUntil time.Time
}

// View derives the connection state from the facts: a revoked
// machine is Revoked; a key held by a live process is Connected; a key let
// go or whose holder died is in Grace until the end of that holding plus
// grace, then Offline; a key never taken is Offline. An end not yet
// recorded counts as now: the next sweep records it.
func View(m *Machine, h Holding, grace time.Duration, now time.Time) HolderView {
	v := HolderView{Machine: m.id, Epoch: h.Epoch}
	switch {
	case m.Revoked():
		v.State = StateRevoked
	case h.Epoch == 0:
		v.State = StateOffline
	case h.Connected():
		v.State = StateConnected
	default:
		end := now
		if m.ended.Epoch == h.Epoch {
			end = m.ended.At
		}
		v.State, v.GraceUntil = StateGrace, end.Add(grace)
		if !now.Before(v.GraceUntil) {
			v.State = StateOffline
		}
	}
	return v
}

// EndHolding returns the end to record for h at now, when h has ended and
// its end is not recorded yet: a revoked machine and a connected key have
// none.
func (m *Machine) EndHolding(h Holding, now time.Time) (HoldingEnd, bool) {
	if m.Revoked() || h.Epoch == 0 || h.Connected() || m.ended.Epoch >= h.Epoch {
		return HoldingEnd{}, false
	}
	return HoldingEnd{Epoch: h.Epoch, At: now}, true
}
