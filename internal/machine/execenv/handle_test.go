package execenv

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// Every world a machine serves an owner has a key under that owner's and
// machine's prefix, and no other owner's or machine's.
func TestLocalWorldKeyPrefixContract(t *testing.T) {
	owner := kernel.OwnerID("owner/with space")
	machine := kernel.MachineID("mach:1/local")
	h := handle{Owner: owner, Machine: machine, Key: "workspace", Inc: "inc-1"}
	ref := h.ref()
	worldKey := ref.Provider + ":" + ref.Handle

	prefix := domain.WorldKeyPrefix(owner, machine)
	if !strings.HasPrefix(worldKey, prefix) {
		t.Fatalf("worldKey %q does not match WorldKeyPrefix %q", worldKey, prefix)
	}
	if otherOwner := domain.WorldKeyPrefix("other-owner", machine); strings.HasPrefix(worldKey, otherOwner) {
		t.Fatalf("worldKey %q unexpectedly matched other owner prefix %q", worldKey, otherOwner)
	}
	if otherMachine := domain.WorldKeyPrefix(owner, "other-machine"); strings.HasPrefix(worldKey, otherMachine) {
		t.Fatalf("worldKey %q unexpectedly matched other machine prefix %q", worldKey, otherMachine)
	}
}
