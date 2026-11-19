package main

import (
	"errors"
	"io"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
)

// A shutdown budget of 5s or less starts, as the old server took any
// positive one (internal/conf/conf.go:497-509): the not-ready wait the
// budget cannot hold is dropped unless the operator set it. One set inside
// the budget is kept; one set past it is still refused (code:platform#33,
// commits-5#68).
func TestShortShutdownBudget(t *testing.T) {
	for _, c := range []struct {
		name    string
		args    []string
		env     map[string]string
		grace   time.Duration
		probe   time.Duration
		wantErr error
	}{
		{"old budget 3s", nil, map[string]string{"SERVER_SHUTDOWN_BUDGET": "3s"}, 3 * time.Second, 0, nil},
		{"grace 5s", []string{"--drain-grace", "5s"}, nil, 5 * time.Second, 0, nil},
		{"grace 6s keeps the delay", []string{"--drain-grace", "6s"}, nil, 6 * time.Second, 5 * time.Second, nil},
		{"delay set inside", []string{"--drain-grace", "3s", "--drain-probe-delay", "1s"}, nil, 3 * time.Second, time.Second, nil},
		{"delay set past it", []string{"--drain-grace", "3s", "--drain-probe-delay", "4s"}, nil, 0, 0, domain.ErrInvalidConfig},
		{"negative budget", nil, map[string]string{"SERVER_SHUTDOWN_BUDGET": "-1s"}, 0, 0, domain.ErrInvalidConfig},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := map[string]string{"MOCHY_STATE_DIR": "/s"}
			for k, v := range c.env {
				env[k] = v
			}
			got, err := parseConfig(c.args, func(k string) string { return env[k] }, io.Discard)
			if c.wantErr != nil {
				if !errors.Is(err, c.wantErr) {
					t.Fatalf("err = %v, want %v", err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tm := got.Raw.Timings; tm.DrainGrace != c.grace || tm.DrainProbeDelay != c.probe {
				t.Fatalf("grace %v probe %v, want %v %v", tm.DrainGrace, tm.DrainProbeDelay, c.grace, c.probe)
			}
		})
	}
}
