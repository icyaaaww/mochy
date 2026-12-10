package domain

import (
	"crypto/ed25519"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// ProtocolVersion is the frame protocol's major.minor version.
type ProtocolVersion struct{ Major, Minor uint16 }

// Supported is the server's [Min, Max] version range.
type Supported struct{ Min, Max ProtocolVersion }

func (v ProtocolVersion) less(o ProtocolVersion) bool {
	return v.Major < o.Major || (v.Major == o.Major && v.Minor < o.Minor)
}

// AtLeast reports whether v is at or above o.
func (v ProtocolVersion) AtLeast(o ProtocolVersion) bool {
	return !v.less(o)
}

// SupportedThrough is the range a server speaks when it writes current:
// every minor of that major up to current.
func SupportedThrough(current ProtocolVersion) Supported {
	return Supported{Min: ProtocolVersion{Major: current.Major}, Max: current}
}

// Negotiate picks the version both sides speak: the lower of client and Max,
// which must lie inside supported and share the client's major.
func Negotiate(client ProtocolVersion, supported Supported) (ProtocolVersion, error) {
	v := client
	if supported.Max.less(v) {
		v = supported.Max
	}
	if v.Major != client.Major || v.less(supported.Min) {
		return ProtocolVersion{}, fmt.Errorf("%w: client %d.%d", ErrProtocolUnsupported, client.Major, client.Minor)
	}
	return v, nil
}

// HelloFrame is the daemon's handshake as the entry decoded it.
type HelloFrame struct {
	Machine      kernel.MachineID
	Version      ProtocolVersion
	Capabilities Capabilities
	Meta         Metadata
	// Open is every call the daemon still has: running, or ended with
	// chunks not yet acked.
	Open []CallID
}

// VerifiedHello is a hello that passed VerifyHello; only it can change a
// machine's capabilities.
type VerifiedHello struct {
	machine   kernel.MachineID
	transport Transport
	version   ProtocolVersion
	caps      Capabilities
	meta      Metadata
	at        time.Time
}

func (h VerifiedHello) Machine() kernel.MachineID  { return h.machine }
func (h VerifiedHello) Transport() Transport       { return h.transport }
func (h VerifiedHello) Version() ProtocolVersion   { return h.version }
func (h VerifiedHello) Capabilities() Capabilities { return h.caps }

// helloContext separates hello signatures from any other use of the key.
const helloContext = "mochy-machine-hello-v1"

// HelloSigningBytes is what the daemon signs: the context string, then the
// nonce and the machine ID, each prefixed with its 4-byte big-endian length,
// then major and minor as 2-byte big-endian. cmd/mochy must produce the same
// bytes.
func HelloSigningBytes(nonce []byte, id kernel.MachineID, v ProtocolVersion) []byte {
	b := []byte(helloContext)
	b = binary.BigEndian.AppendUint32(b, uint32(len(nonce)))
	b = append(b, nonce...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(id)))
	b = append(b, id...)
	b = binary.BigEndian.AppendUint16(b, v.Major)
	return binary.BigEndian.AppendUint16(b, v.Minor)
}

// VerifyHello admits a hello. A local machine accepts only inproc and is
// exempt from signing there, since an in-process peer cannot be an impostor;
// a paired machine accepts only ws with a fresh nonce and an ed25519
// signature (D-machine-6). The hello must already carry the negotiated
// version.
func VerifyHello(m *Machine, t Transport, n Nonce, sig []byte, hello HelloFrame, now time.Time) (VerifiedHello, error) {
	if hello.Machine != m.id {
		return VerifiedHello{}, ErrWrongMachine
	}
	if m.Revoked() {
		return VerifiedHello{}, ErrMachineRevoked
	}
	switch {
	case m.origin == OriginLocal && t == TransportInproc:
	case m.origin == OriginPaired && t == TransportWS:
		if len(n.Value) == 0 || !now.Before(n.ExpiresAt) {
			return VerifiedHello{}, ErrBadSignature
		}
		msg := HelloSigningBytes(n.Value, hello.Machine, hello.Version)
		if !m.pub.Valid() || !ed25519.Verify(ed25519.PublicKey(m.pub), msg, sig) {
			return VerifiedHello{}, ErrBadSignature
		}
	default:
		return VerifiedHello{}, ErrTransportMismatch
	}
	return VerifiedHello{machine: m.id, transport: t, version: hello.Version, caps: hello.Capabilities, meta: hello.Meta, at: now}, nil
}

// CheckPairable rejects a key that already names a machine: a revoked one
// can never pair again (D-machine-11).
func CheckPairable(fp Fingerprint, existing *Machine) error {
	if existing == nil || existing.fp != fp {
		return nil
	}
	if existing.Revoked() {
		return ErrKeyRevoked
	}
	return ErrAlreadyPaired
}
