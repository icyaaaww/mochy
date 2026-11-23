package domain

import "github.com/mochyai/mochy/internal/kernel"

// DefaultMachine is the machine a branch with no focus works on, from the
// owner's machines that are not revoked. On a deployment without a sandbox
// and with only one machine, there is nowhere else to run, so that machine
// is always the default. Otherwise it is the owner's default when one is
// set and still among them ("" is a choice of none), else this server's
// own host when they never chose. Without any of these there is none, and
// the branch works in the deployment's sandbox or reports no focus.
func DefaultMachine(def kernel.MachineID, set bool, owned []MachineInfo, sandbox bool) (MachineInfo, bool) {
	if !sandbox && len(owned) == 1 {
		return owned[0], true
	}
	for _, m := range owned {
		if set && m.Machine == def || !set && m.Host {
			return m, true
		}
	}
	return MachineInfo{}, false
}
