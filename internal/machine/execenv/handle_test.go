package execenv

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestLocalWorldKeyPrefixContract(t *testing.T) {
	owner := kernel.OwnerID("owner/with space")
	machine := kernel.MachineID("mach:1/local")
	h := handle{Owner: owner, Machine: machine, Key: "workspace", Inc: "inc-1"}
	ref := h.ref()
	worldKey := ref.Provider + ":" + ref.Handle

	prefix := LocalWorldKeyPrefix(owner, machine)
	if !strings.HasPrefix(worldKey, prefix) {
		t.Fatalf("worldKey %q does not match LocalWorldKeyPrefix %q", worldKey, prefix)
	}
	if otherOwner := LocalWorldKeyPrefix("other-owner", machine); strings.HasPrefix(worldKey, otherOwner) {
		t.Fatalf("worldKey %q unexpectedly matched other owner prefix %q", worldKey, otherOwner)
	}
	if otherMachine := LocalWorldKeyPrefix(owner, "other-machine"); strings.HasPrefix(worldKey, otherMachine) {
		t.Fatalf("worldKey %q unexpectedly matched other machine prefix %q", worldKey, otherMachine)
	}
}
