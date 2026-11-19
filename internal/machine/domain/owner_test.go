package domain

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// Ported from the old TestCheckMachineOwner: an empty caller or an ownerless
// machine is always refused, never read as single tenant.
func TestCheckOwner(t *testing.T) {
	pub, _ := testKey(3)
	machineOf := func(owner kernel.OwnerID) *Machine {
		m := NewPairedMachine(MachinePaired{Owner: owner, MachineID: machineIDOf(pub), PublicKey: pub, Fingerprint: FingerprintOf(pub), Name: "box"})
		return m
	}
	tests := []struct {
		name    string
		caller  kernel.OwnerID
		owner   kernel.OwnerID
		allowed bool
	}{
		{"owner", "alice", "alice", true},
		{"unauthenticated caller", "", "alice", false},
		{"ownerless machine", "alice", "", false},
		{"both empty never means single tenant", "", "", false},
		{"other user", "alice", "bob", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := machineOf(tt.owner).CheckOwner(tt.caller)
			if tt.allowed != (err == nil) || (!tt.allowed && !errors.Is(err, ErrNotOwner)) {
				t.Fatalf("err = %v, allowed = %v", err, tt.allowed)
			}
		})
	}
}
