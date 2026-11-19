package domain

import (
	"errors"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func kernelPrincipal(o string) kernel.Principal { return kernel.Principal{Owner: kernel.OwnerID(o)} }

// endedAt is a machine whose holding of epoch ended at at.
func endedAt(epoch Epoch, at time.Time) *Machine {
	m := NewLocalMachine("alice", "i", Metadata{})
	m.ended = HoldingEnd{Epoch: epoch, At: at}
	return m
}

// Connected is the key held by a live process; Grace runs from the
// recorded end of that holding (now while unrecorded) for grace; a key
// never taken is Offline and a revoked machine Revoked whatever its key.
func TestViewDerivesTheConnectionFromTheKey(t *testing.T) {
	const grace = 30 * time.Second
	paired := NewPairedMachine(MachinePaired{Owner: "alice", MachineID: "m1", Name: "box"})
	revoked := NewPairedMachine(MachinePaired{Owner: "alice", MachineID: "m2", Name: "box"})
	if _, err := revoked.Revoke(kernelPrincipal("alice"), t0); err != nil {
		t.Fatal(err)
	}
	live := Holding{Epoch: 4, Held: true, Live: true}
	dead := Holding{Epoch: 4, Held: true}
	released := Holding{Epoch: 4}
	tests := []struct {
		name     string
		m        *Machine
		h        Holding
		now      time.Time
		heldHere bool
		state    HolderState
		until    time.Time
		route    RouteKind
		wait     bool
		err      error
		presence Presence
	}{
		{"never taken", paired, Holding{}, t0, false, StateOffline, time.Time{}, 0, false, ErrMachineOffline, PresenceOffline},
		{"held here", paired, live, t0, true, StateConnected, time.Time{}, RouteLocal, false, nil, PresenceOnline},
		{"held elsewhere", paired, live, t0, false, StateConnected, time.Time{}, RouteRemote, false, nil, PresenceOnline},
		{"revoked, key still live", revoked, live, t0, true, StateRevoked, time.Time{}, 0, false, ErrMachineRevoked, PresenceRevoked},
		{"let go, end recorded", endedAt(4, t0), released, t0.Add(time.Second), false, StateGrace, t0.Add(grace), RouteRemote, true, nil, PresenceReconnecting},
		{"let go, grace over", endedAt(4, t0), released, t0.Add(grace), false, StateOffline, t0.Add(grace), 0, false, ErrMachineOffline, PresenceOffline},
		{"holder died, end recorded", endedAt(4, t0), dead, t0.Add(grace - time.Second), false, StateGrace, t0.Add(grace), RouteRemote, true, nil, PresenceReconnecting},
		{"holder died, end not recorded", paired, dead, t0.Add(time.Hour), false, StateGrace, t0.Add(time.Hour + grace), RouteRemote, true, nil, PresenceReconnecting},
		{"end of an earlier holding", endedAt(3, t0), released, t0.Add(time.Hour), false, StateGrace, t0.Add(time.Hour + grace), RouteRemote, true, nil, PresenceReconnecting},
		{"ended long ago, no moment", endedAt(4, time.Time{}), released, t0, false, StateOffline, time.Time{}.Add(grace), 0, false, ErrMachineOffline, PresenceOffline},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hv := View(tt.m, tt.h, grace, tt.now)
			if hv.State != tt.state || !hv.GraceUntil.Equal(tt.until) {
				t.Fatalf("view %+v, want %v until %v", hv, tt.state, tt.until)
			}
			r, err := RouteCall(tt.m, hv, tt.heldHere)
			if !errors.Is(err, tt.err) || r.Kind != tt.route || r.Wait != tt.wait {
				t.Fatalf("route %+v %v", r, err)
			}
			if p := Status(tt.m, hv).Presence; p != tt.presence {
				t.Fatalf("presence %v, want %v", p, tt.presence)
			}
		})
	}
}

// An end is recorded once per holding, only for a key that is no longer
// connected, and never for a revoked machine.
func TestEndHolding(t *testing.T) {
	revoked := NewPairedMachine(MachinePaired{Owner: "alice", MachineID: "m2", Name: "box"})
	if _, err := revoked.Revoke(kernelPrincipal("alice"), t0); err != nil {
		t.Fatal(err)
	}
	fresh := NewLocalMachine("alice", "i", Metadata{})
	tests := []struct {
		name string
		m    *Machine
		h    Holding
		ok   bool
	}{
		{"connected", fresh, Holding{Epoch: 2, Held: true, Live: true}, false},
		{"never taken", fresh, Holding{}, false},
		{"holder died", fresh, Holding{Epoch: 2, Held: true}, true},
		{"let go", fresh, Holding{Epoch: 2}, true},
		{"already recorded", endedAt(2, t0), Holding{Epoch: 2}, false},
		{"a later holding ended", endedAt(1, t0), Holding{Epoch: 2}, true},
		{"revoked", revoked, Holding{Epoch: 2}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			end, ok := tt.m.EndHolding(tt.h, t0.Add(time.Minute))
			if ok != tt.ok || ok && (end.Epoch != tt.h.Epoch || !end.At.Equal(t0.Add(time.Minute))) {
				t.Fatalf("end %+v %v, want %v", end, ok, tt.ok)
			}
		})
	}
}
