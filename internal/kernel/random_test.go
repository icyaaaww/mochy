package kernel_test

import (
	"regexp"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

var (
	hexOnly = regexp.MustCompile(`^[0-9a-f]*$`)
	uuidV4  = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
)

// RandomHex is n random bytes in lower-case hex; two calls differ.
func TestRandomHex(t *testing.T) {
	for _, n := range []int{0, 1, 6, 8, 12, 16} {
		got := kernel.RandomHex(n)
		if len(got) != 2*n || !hexOnly.MatchString(got) {
			t.Fatalf("RandomHex(%d) = %q, want %d lower-case hex digits", n, got, 2*n)
		}
	}
	if a, b := kernel.RandomHex(16), kernel.RandomHex(16); a == b {
		t.Fatalf("two RandomHex(16) calls gave %q", a)
	}
}

// NewID is the prefix and 32 hex digits, a well-formed id of its type.
func TestNewID(t *testing.T) {
	id := kernel.NewID[kernel.RunID]("r")
	if len(id) != 33 || id[0] != 'r' || !hexOnly.MatchString(string(id[1:])) {
		t.Fatalf("NewID = %q, want r and 32 hex digits", id)
	}
	if _, err := kernel.ParseID[kernel.RunID](string(id)); err != nil {
		t.Fatalf("ParseID(%q) = %v", id, err)
	}
	if bare := kernel.NewID[kernel.TreeID](""); len(bare) != 32 || !hexOnly.MatchString(string(bare)) {
		t.Fatalf("NewID without a prefix = %q", bare)
	}
	if kernel.NewID[kernel.RunID]("r") == id {
		t.Fatal("two NewID calls gave the same id")
	}
}

// NewUUID is a canonical version 4 UUID: version nibble 4, variant 8 to b.
func TestNewUUID(t *testing.T) {
	seen := map[string]bool{}
	for range 64 {
		u := kernel.NewUUID()
		if !uuidV4.MatchString(u) {
			t.Fatalf("NewUUID = %q, not a version 4 UUID", u)
		}
		if seen[u] {
			t.Fatalf("NewUUID repeated %q", u)
		}
		seen[u] = true
	}
}
