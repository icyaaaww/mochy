// Package netguard is the dial guard for web fetches. It resolves the target
// itself, checks every resolved IP against a Policy and dials only an IP it
// has checked, so DNS rebinding and redirects to refused addresses fail at
// dial time. A configured proxy is reached only after the target IP passed.
//
// The package imports only context, net and net/url.
package netguard

import "net"

// Policy is the web dial policy. Loopback, unspecified, link-local (cloud
// metadata included), multicast, broadcast, 0.0.0.0/8 and the known metadata
// addresses are always refused; there is no switch for them. Private ranges
// (RFC 1918, ULA, RFC 6598 shared space) are refused unless AllowPrivate.
type Policy struct {
	AllowPrivate bool
}

// metadata lists instance-metadata addresses outside link-local space:
// Alibaba Cloud (inside 100.64.0.0/10) and AWS IPv6 (inside fc00::/7).
var metadata = []net.IP{
	net.ParseIP("100.100.100.200"),
	net.ParseIP("fd00:ec2::254"),
}

// refusal names why ip is refused, or is empty when ip may be dialed.
// net.IP methods treat IPv4-mapped IPv6 addresses as their IPv4 form.
func (p Policy) refusal(ip net.IP) string {
	switch {
	case ip.IsLoopback():
		return "loopback"
	case ip.IsUnspecified():
		return "unspecified"
	case ip.IsLinkLocalUnicast():
		return "link-local"
	case ip.IsMulticast():
		return "multicast"
	case isMetadata(ip):
		return "metadata"
	}
	if v4 := ip.To4(); v4 != nil {
		switch {
		case v4[0] == 0:
			return "this-network"
		case v4.Equal(net.IPv4bcast):
			return "broadcast"
		}
	}
	if !p.AllowPrivate && isPrivate(ip) {
		return "private"
	}
	return ""
}

func isMetadata(ip net.IP) bool {
	for _, m := range metadata {
		if ip.Equal(m) {
			return true
		}
	}
	return false
}

func isPrivate(ip net.IP) bool {
	if ip.IsPrivate() {
		return true
	}
	v4 := ip.To4()
	return v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 // 100.64.0.0/10
}

// blockedError is the refusal a Dialer returns. Fetch providers detect it
// through its Blocked method.
type blockedError struct {
	addr, ip, reason string
}

func (e *blockedError) Error() string {
	return "netguard: dial " + e.addr + ": " + e.ip + " is " + e.reason + " and refused by policy"
}

func (*blockedError) Blocked() bool { return true }

// textError is a constant error message.
type textError string

func (e textError) Error() string { return string(e) }
