package domain

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
)

// SendPhase is how far a direct attempt got. Phases are ordered.
type SendPhase int

const (
	PhaseNotStarted SendPhase = iota
	PhaseResolving
	PhaseConnecting
	PhaseConnAcquired
	PhaseRequestWritten
	PhaseHeadReceived
	PhaseStreaming
)

// Failure is a domain verdict on a failed attempt.
type Failure struct {
	Kind      Kind
	Reason    Reason
	MaybeSent bool
}

// AsError turns f into the Error carrying cause.
func (f Failure) AsError(cause error) *Error {
	return &Error{Kind: f.Kind, MaybeSent: f.MaybeSent, Reason: f.Reason, Err: cause}
}

// ClassifyDirectFailure is the only MaybeSent rule for direct sends: once a
// connection is acquired the bytes may have left, before that they cannot.
func ClassifyDirectFailure(reached SendPhase, r Reason) Failure {
	if reached >= PhaseConnAcquired {
		return Failure{Kind: KindInterrupted, Reason: r, MaybeSent: true}
	}
	return Failure{Kind: KindUnreachable, Reason: r}
}

// NetPolicy is built by host per deployment form and applies to direct only.
type NetPolicy struct {
	BlockPrivateNetworks bool
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// CheckDialAddr always rejects link-local addresses, where cloud metadata
// lives, and rejects every other non-public address when the policy blocks
// private networks. It must run on every IP actually dialed (DNS rebinding).
func CheckDialAddr(p NetPolicy, ip netip.Addr) error {
	ip = ip.Unmap()
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
		return Refuse(ReasonPrivateNetwork, ip.String())
	}
	if !p.BlockPrivateNetworks {
		return nil
	}
	if !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip) {
		return Refuse(ReasonPrivateNetwork, ip.String())
	}
	return nil
}

// ValidateTarget checks the shape of t: a valid Location, and a Machine for
// the machine location.
func ValidateTarget(t Target) error {
	if !t.Location.Valid() {
		return Refuse(ReasonInvalidRequest, fmt.Sprintf("location %q", t.Location))
	}
	if t.Location == LocationMachine && t.Machine == "" {
		return Refuse(ReasonInvalidRequest, "machine target without machine id")
	}
	return nil
}

// ValidateRequest checks what every provider must refuse before sending: a
// non-http(s) URL, and a Header already carrying Auth.Header.
func ValidateRequest(r Request) error {
	u, err := url.Parse(r.URL)
	if err != nil {
		return Refuse(ReasonInvalidRequest, "url does not parse")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return Refuse(ReasonInvalidRequest, "url must be absolute http or https")
	}
	if r.Auth.Header != "" && len(r.Header.Values(r.Auth.Header)) > 0 {
		return Refuse(ReasonForbiddenHeader, http.CanonicalHeaderKey(r.Auth.Header))
	}
	return nil
}

// DirectReadiness: the server can always send.
func DirectReadiness() Readiness { return Ready() }

// MachineStatus is the machine context's snapshot; egress does not own it.
type MachineStatus struct {
	Online, Reconnecting, Revoked, HasHttpRelay bool
}

// MachineReadiness checks Revoked, then Online or Reconnecting, then HasHttpRelay.
// A reconnecting machine is within its reconnect grace window, which the relay
// waits out before giving up.
func MachineReadiness(m MachineStatus) Readiness {
	switch {
	case m.Revoked:
		return NotReady(ReasonMachineRevoked, "")
	case !m.Online && !m.Reconnecting:
		return NotReady(ReasonMachineOffline, "")
	case !m.HasHttpRelay:
		return NotReady(ReasonMachineNoRelay, "")
	}
	return Ready()
}
