package app_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
)

// A deployment's configured grace becomes the service's: unset is the
// default, a configured value is itself, and a configured zero (calls fail
// at once) is the shortest wait there is, since Config.Grace's own zero
// means the default.
func TestGraceOf(t *testing.T) {
	d := func(v time.Duration) *time.Duration { return &v }
	for _, tt := range []struct {
		name string
		in   *time.Duration
		want time.Duration
	}{
		{"unset", nil, app.DefaultGrace},
		{"configured", d(45 * time.Second), 45 * time.Second},
		{"zero fails at once", d(0), time.Nanosecond},
		{"negative is no wait", d(-time.Second), time.Nanosecond},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := app.GraceOf(tt.in); got != tt.want {
				t.Fatalf("GraceOf = %v, want %v", got, tt.want)
			}
		})
	}
	if app.DefaultGrace != 120*time.Second || app.DefaultStartupWait != 30*time.Second {
		t.Fatalf("defaults moved: grace %v, startup wait %v", app.DefaultGrace, app.DefaultStartupWait)
	}
}
