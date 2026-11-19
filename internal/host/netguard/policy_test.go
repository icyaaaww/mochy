package netguard

import (
	stdbase64 "encoding/base64"
	"net"
	"testing"
)

func TestPolicyClassifiesAddresses(t *testing.T) {
	cases := []struct {
		ip string
		// want is the refusal reason with AllowPrivate false; wantAllowed is
		// the reason with AllowPrivate true.
		want, wantAllowed string
	}{
		{"127.0.0.1", "loopback", "loopback"},
		{"127.255.0.9", "loopback", "loopback"},
		{"::1", "loopback", "loopback"},
		{"::ffff:127.0.0.1", "loopback", "loopback"},
		{"0.0.0.0", "unspecified", "unspecified"},
		{"::", "unspecified", "unspecified"},
		{"0.1.2.3", "this-network", "this-network"},
		{"169.254.169.254", "link-local", "link-local"},
		{"::ffff:169.254.169.254", "link-local", "link-local"},
		{"fe80::1", "link-local", "link-local"},
		{"100.100.100.200", "metadata", "metadata"},
		{"fd00:ec2::254", "metadata", "metadata"},
		{"224.0.0.1", "multicast", "multicast"},
		{"ff02::1", "multicast", "multicast"},
		{"255.255.255.255", "broadcast", "broadcast"},
		{"10.0.0.1", "private", ""},
		{"::ffff:10.1.2.3", "private", ""},
		{"172.16.0.1", "private", ""},
		{"172.31.255.255", "private", ""},
		{"192.168.1.1", "private", ""},
		{"100.64.0.1", "private", ""},
		{"100.127.255.255", "private", ""},
		{"fd12:3456::1", "private", ""},
		{"8.8.8.8", "", ""},
		{"172.32.0.1", "", ""},
		{"100.128.0.1", "", ""},
		{"203.0.113.7", "", ""},
		{"2606:4700::1111", "", ""},
		// 钉待定行为：其它写法的被拒 IPv4 地址今天放行
		// Addresses that embed or resemble a refused IPv4 one in another
		// form pass today. The old guard was only loopback, private and
		// link-local, so no refusal is added here; the owner decides whether
		// any of them should be.
		{"64:ff9b::7f00:1", "", ""},
		{"2002:7f00:1::", "", ""},
		{"::7f00:1", "", ""},
		{"198.18.0.1", "", ""},
		{"240.0.0.1", "", ""},
	}
	for _, tc := range cases {
		ip := net.ParseIP(tc.ip)
		if ip == nil {
			t.Fatalf("bad test IP %q", tc.ip)
		}
		if got := (Policy{}).refusal(ip); got != tc.want {
			t.Errorf("Policy{}.refusal(%s) = %q, want %q", tc.ip, got, tc.want)
		}
		if got := (Policy{AllowPrivate: true}).refusal(ip); got != tc.wantAllowed {
			t.Errorf("Policy{AllowPrivate}.refusal(%s) = %q, want %q", tc.ip, got, tc.wantAllowed)
		}
	}
}

func TestBase64MatchesStdlib(t *testing.T) {
	for _, s := range []string{"", "a", "ab", "abc", "abcd", "user:pässwörd", "u:"} {
		if got, want := base64(s), stdbase64.StdEncoding.EncodeToString([]byte(s)); got != want {
			t.Errorf("base64(%q) = %q, want %q", s, got, want)
		}
	}
}
