package domain

import (
	"net/netip"
	"testing"
)

// TestDesktopListen: one install always gets the same loopback port, inside
// the range below every ephemeral range, and installs spread over it.
func TestDesktopListen(t *testing.T) {
	seen := map[string]bool{}
	for _, id := range []string{"", "a", "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210", "b"} {
		addr := DesktopListen(id)
		if again := DesktopListen(id); again != addr {
			t.Fatalf("%q: %s then %s", id, addr, again)
		}
		ap, err := netip.ParseAddrPort(addr)
		if err != nil {
			t.Fatal(err)
		}
		if !ap.Addr().IsLoopback() || ap.Port() < desktopPortLow || ap.Port() >= desktopPortHigh {
			t.Fatalf("%q: %s outside 127.0.0.1:[%d, %d)", id, addr, desktopPortLow, desktopPortHigh)
		}
		seen[addr] = true
	}
	if len(seen) < 4 {
		t.Fatalf("five installs share %d ports", len(seen))
	}
}
