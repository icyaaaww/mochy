package domain

import (
	"fmt"
	"strings"
)

// OpKind names a primitive as "<capability>.<verb>", e.g. "exec.run" or
// "httprelay.request". The world kinds need no capability: every daemon
// keeps world directories.
type OpKind string

const (
	OpWorldEnsure  OpKind = "world.ensure"
	OpWorldDestroy OpKind = "world.destroy"
	OpFSWalk       OpKind = "fs.walk"
	OpFSPut        OpKind = "fs.put"
	OpFSGet        OpKind = "fs.get"
	OpFSRename     OpKind = "fs.rename"
	OpPreview      OpKind = "preview.loopback"
)

// ProtoWalk is the minimum negotiated protocol version that supports fs.walk.
var ProtoWalk = ProtocolVersion{Major: 1, Minor: 1}

// ProtoPut is the minimum negotiated protocol version that supports fs.put.
var ProtoPut = ProtocolVersion{Major: 1, Minor: 2}

// ProtoGet is the minimum negotiated protocol version that supports fs.get.
var ProtoGet = ProtocolVersion{Major: 1, Minor: 3}

// ProtoRelayWrote is the minimum negotiated protocol version under which a
// daemon emits an empty progress chunk before RelayHead once the upstream
// request has been written.
var ProtoRelayWrote = ProtocolVersion{Major: 1, Minor: 4}

// ProtoRename is the minimum negotiated protocol version that supports fs.rename.
var ProtoRename = ProtocolVersion{Major: 1, Minor: 5}

// ProtoPreview supports connections to a paired computer's own loopback ports.
var ProtoPreview = ProtocolVersion{Major: 1, Minor: 6}

var minProto = map[OpKind]ProtocolVersion{
	OpPreview:  ProtoPreview,
	OpFSWalk:   ProtoWalk,
	OpFSPut:    ProtoPut,
	OpFSGet:    ProtoGet,
	OpFSRename: ProtoRename,
}

// Op is one bounded primitive: a kind plus a payload only the daemon reads.
type Op struct {
	Kind    OpKind
	Payload []byte
}

func (k OpKind) capability() string {
	c, _, _ := strings.Cut(string(k), ".")
	return c
}

// Supports reports ErrCapabilityMissing unless caps can run kind.
func (c Capabilities) Supports(kind OpKind) error {
	verb, ok := strings.CutPrefix(string(kind), kind.capability()+".")
	if !ok || verb == "" {
		return fmt.Errorf("%w: op kind %q", ErrInvalid, kind)
	}
	var have bool
	switch kind.capability() {
	case "world":
		if kind != OpWorldEnsure && kind != OpWorldDestroy {
			return fmt.Errorf("%w: op kind %q", ErrInvalid, kind)
		}
		have = true
	case "exec":
		have = c.Exec
	case "fs":
		have = c.FS
	case "process":
		have = c.Process
	case "preview":
		have = kind == OpPreview && c.Preview
	case "httprelay":
		have = c.HTTPRelay
	default:
		return fmt.Errorf("%w: op kind %q", ErrInvalid, kind)
	}
	if !have {
		return fmt.Errorf("%w: %s", ErrCapabilityMissing, kind)
	}
	return nil
}

// SupportsPreview keeps the built-in desktop path available to older clients.
func SupportsPreview(origin Origin, version ProtocolVersion, caps Capabilities) bool {
	return origin == OriginLocal || (origin == OriginPaired && version.AtLeast(ProtoPreview) && caps.Supports(OpPreview) == nil)
}
