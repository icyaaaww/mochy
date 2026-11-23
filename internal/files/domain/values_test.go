package domain

import (
	"regexp"
	"testing"
)

var uuidV4Re = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewSpaceID(t *testing.T) {
	seen := map[string]bool{}
	for range 64 {
		id := NewSpaceID()
		if !uuidV4Re.MatchString(id) {
			t.Fatalf("NewSpaceID() = %q, want canonical lowercase UUID v4", id)
		}
		if seen[id] {
			t.Fatalf("duplicate space id %q", id)
		}
		seen[id] = true
	}
}
