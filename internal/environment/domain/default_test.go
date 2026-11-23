package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// DefaultMachine: without a sandbox, a lone machine is always the default
// (nowhere else to run); otherwise the owner's chosen default when set and
// still owned ("" is none), else the server's own host; never one of
// several paired machines the owner did not choose, and never a paired
// machine where a sandbox can run the branch instead.
func TestDefaultMachine(t *testing.T) {
	host := MachineInfo{Machine: "m-host", Owner: "o", Host: true}
	laptop := MachineInfo{Machine: "m-laptop", Owner: "o"}
	other := MachineInfo{Machine: "m-other", Owner: "o"}
	for _, tc := range []struct {
		name    string
		def     kernel.MachineID
		set     bool
		owned   []MachineInfo
		sandbox bool
		want    kernel.MachineID
	}{
		{"desktop, never chosen: the host", "", false, []MachineInfo{laptop, host}, false, "m-host"},
		{"no sandbox, never chosen, one machine: it", "", false, []MachineInfo{laptop}, false, "m-laptop"},
		{"no sandbox, chosen none, one machine: still the only one", "", true, []MachineInfo{laptop}, false, "m-laptop"},
		{"no sandbox, chosen none, host alone: still the host", "", true, []MachineInfo{host}, false, "m-host"},
		{"no sandbox, chosen gone, one machine left: the remaining one", "m-gone", true, []MachineInfo{laptop}, false, "m-laptop"},
		{"no sandbox, chosen gone, host alone left: the host", "m-gone", true, []MachineInfo{host}, false, "m-host"},
		{"sandbox, never chosen, one machine: none", "", false, []MachineInfo{laptop}, true, ""},
		{"sandbox, chosen none, host present: none", "", true, []MachineInfo{host}, true, ""},
		{"no sandbox, never chosen, two machines: none", "", false, []MachineInfo{laptop, other}, false, ""},
		{"no machines: none", "", false, nil, false, ""},
		{"chosen laptop over the host", "m-laptop", true, []MachineInfo{host, laptop}, false, "m-laptop"},
		{"chosen host", "m-host", true, []MachineInfo{host, laptop}, false, "m-host"},
		{"chosen none, two machines, no sandbox: none", "", true, []MachineInfo{host, laptop}, false, ""},
		{"chosen machine gone, two machines left: none", "m-gone", true, []MachineInfo{host, laptop}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, ok := DefaultMachine(tc.def, tc.set, tc.owned, tc.sandbox)
			if got := m.Machine; ok != (tc.want != "") || got != tc.want {
				t.Fatalf("DefaultMachine = %q, %v; want %q", got, ok, tc.want)
			}
		})
	}
}
