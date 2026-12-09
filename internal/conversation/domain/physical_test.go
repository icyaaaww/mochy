package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestClampPhysicalRange(t *testing.T) {
	tests := []struct {
		name           string
		from, to, head kernel.Seq
		wantLo, wantHi kernel.Seq
		wantOK         bool
	}{
		{"normal", 2, 5, 10, 2, 5, true},
		{"skips genesis", 1, 4, 10, 2, 4, true},
		{"zero from skips genesis", 0, 3, 10, 2, 3, true},
		{"clamps to head", 3, 20, 6, 3, 6, true},
		{"only genesis requested", 1, 1, 10, 2, 1, false},
		{"head is genesis only", 2, 5, 1, 0, 0, false},
		{"zero to is empty", 2, 0, 10, 0, 0, false},
		{"from past head", 12, 15, 10, 12, 10, false},
		{"inverted", 6, 4, 10, 6, 4, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lo, hi, ok := ClampPhysicalRange(tc.from, tc.to, tc.head)
			if ok != tc.wantOK || lo != tc.wantLo || hi != tc.wantHi {
				t.Fatalf("ClampPhysicalRange(%d,%d,%d) = (%d,%d,%v), want (%d,%d,%v)",
					tc.from, tc.to, tc.head, lo, hi, ok, tc.wantLo, tc.wantHi, tc.wantOK)
			}
		})
	}
}
