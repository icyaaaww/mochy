package execenv_test

import (
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
)

func TestGuardCheck(t *testing.T) {
	tests := []struct {
		name   string
		g      execenv.Guard
		exists bool
		cur    execenv.Version
		want   error
	}{
		{"zero is any, absent", execenv.Guard{}, false, "", nil},
		{"any, present", execenv.Any(), true, "v1", nil},
		{"create, absent", execenv.CreateIfAbsent(), false, "", nil},
		{"create, present", execenv.CreateIfAbsent(), true, "v1", execenv.ErrVersionConflict},
		{"version, same", execenv.IfVersion("v1"), true, "v1", nil},
		{"version, changed", execenv.IfVersion("v1"), true, "v2", execenv.ErrVersionConflict},
		{"version, absent", execenv.IfVersion("v1"), false, "", execenv.ErrVersionConflict},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.g.Check(tc.exists, tc.cur); !errors.Is(err, tc.want) || (tc.want == nil) != (err == nil) {
				t.Fatalf("Check(%v, %q) = %v, want %v", tc.exists, tc.cur, err, tc.want)
			}
		})
	}
}

func TestGuardVersion(t *testing.T) {
	tests := []struct {
		name   string
		g      execenv.Guard
		want   execenv.Version
		wantOK bool
	}{
		{"zero", execenv.Guard{}, "", false},
		{"any", execenv.Any(), "", false},
		{"create", execenv.CreateIfAbsent(), "", false},
		{"version", execenv.IfVersion("v1"), "v1", true},
		{"empty version", execenv.IfVersion(""), "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, ok := tc.g.Version()
			if v != tc.want || ok != tc.wantOK {
				t.Fatalf("Version() = %q, %v, want %q, %v", v, ok, tc.want, tc.wantOK)
			}
		})
	}
}
