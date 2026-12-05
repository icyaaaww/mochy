package toolrt_test

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/toolrt"
)

func TestIsMonitorTaskID(t *testing.T) {
	hex32 := "0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		name string
		id   string
		want bool
	}{
		{"monitor", "m" + hex32, true},
		{"all zero", "m" + strings.Repeat("0", 32), true},
		{"all f", "m" + strings.Repeat("f", 32), true},
		{"empty", "", false},
		{"prefix only", "m", false},
		{"one digit short", "m" + hex32[:31], false},
		{"one digit long", "m" + hex32 + "0", false},
		{"machine id", "m" + hex32[:24], false},
		{"upper hex", "m" + strings.ToUpper(hex32), false},
		{"non hex", "m" + hex32[:31] + "g", false},
		{"exec id", "x" + hex32, false},
		{"upper prefix", "M" + hex32, false},
		{"padded", " m" + hex32[:31], false},
		{"run id", "run_" + hex32[:29], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolrt.IsMonitorTaskID(tc.id); got != tc.want {
				t.Fatalf("IsMonitorTaskID(%q) = %v, want %v", tc.id, got, tc.want)
			}
		})
	}
}
