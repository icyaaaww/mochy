package execenv

import (
	"errors"
	"net/url"
	"strings"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

// handle is Ref.Handle decoded: "owner/machine/worldKey/incarnation", each
// part path-escaped. Every call re-checks Owner against the machine's
// owner, so a forged handle reaches nothing.
type handle struct {
	Owner   kernel.OwnerID
	Machine kernel.MachineID
	Key     string
	Inc     string
}

var errHandle = errors.New("machine: malformed world handle")

// LocalWorldKeyPrefix is the trusted WorldKey prefix for every world served by
// (owner, machine) on this provider. Callers matching local-host worlds share
// this constructor with handle.ref() so path-escaping stays single-owner.
func LocalWorldKeyPrefix(owner kernel.OwnerID, machine kernel.MachineID) string {
	return ProviderID + ":" + url.PathEscape(string(owner)) + "/" + url.PathEscape(string(machine)) + "/"
}

func (h handle) ref() execenv.Ref {
	parts := []string{string(h.Owner), string(h.Machine), h.Key, h.Inc}
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return execenv.Ref{Provider: ProviderID, Handle: strings.Join(parts, "/")}
}

func parseHandle(s string) (handle, error) {
	parts := strings.Split(s, "/")
	if len(parts) != 4 {
		return handle{}, errHandle
	}
	for i, p := range parts {
		u, err := url.PathUnescape(p)
		if err != nil || u == "" {
			return handle{}, errHandle
		}
		parts[i] = u
	}
	owner, err := kernel.ParseID[kernel.OwnerID](parts[0])
	if err != nil {
		return handle{}, errHandle
	}
	machine, err := kernel.ParseID[kernel.MachineID](parts[1])
	if err != nil {
		return handle{}, errHandle
	}
	return handle{Owner: owner, Machine: machine, Key: parts[2], Inc: parts[3]}, nil
}

func (h handle) world() worldRef { return worldRef{Key: h.Key, Inc: h.Inc} }
