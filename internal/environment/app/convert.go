package app

import (
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

// machineMount is the one mount environment asks of a machine.
const machineMount = "default"

// MachineKey is the execenv.WorldKey of a paired machine's world, in the
// machine provider's <machine>/<mount> form. It depends only on the machine,
// so every branch mounting it shares one world; the machine provider fences
// the owner through Spec.Owner.
func MachineKey(m kernel.MachineID) execenv.WorldKey {
	return execenv.WorldKey(string(m) + "/" + machineMount)
}

// machineSpec is the Ensure spec of a machine world: the owner only, so the
// machine picks its own working directory.
func machineSpec(o kernel.OwnerID) execenv.Spec {
	return execenv.Spec{Owner: o}
}
