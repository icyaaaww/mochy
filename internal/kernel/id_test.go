package kernel

import (
	"errors"
	"strings"
	"testing"
)

func TestParseID(t *testing.T) {
	tests := []struct {
		name string
		in   string
		ok   bool
	}{
		{"letters digits dash underscore", "Ab9-_z", true},
		{"single byte", "a", true},
		{"max length", strings.Repeat("a", MaxIDLen), true},
		{"empty", "", false},
		{"too long", strings.Repeat("a", MaxIDLen+1), false},
		{"key separator colon", "branch:1", false},
		{"key separator slash", "a/b", false},
		{"space", "a b", false},
		{"non ascii", "é", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseID[BranchID](tt.in)
			if tt.ok {
				if err != nil || string(got) != tt.in {
					t.Fatalf("ParseID(%q) = %q, %v; want %q, nil", tt.in, got, err, tt.in)
				}
				return
			}
			if !errors.Is(err, ErrInvalidID) || got != "" {
				t.Fatalf("ParseID(%q) = %q, %v; want ErrInvalidID", tt.in, got, err)
			}
		})
	}
}

func TestParseIDEveryType(t *testing.T) {
	const s = "id_1"
	checks := []func() (string, error){
		func() (string, error) { v, err := ParseID[OwnerID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[TreeID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[BranchID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[NodeID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[RunID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[ExecID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[MachineID](s); return string(v), err },
		func() (string, error) { v, err := ParseID[RequestID](s); return string(v), err },
	}
	for i, c := range checks {
		if got, err := c(); err != nil || got != s {
			t.Errorf("type %d: got %q, %v", i, got, err)
		}
	}
}
