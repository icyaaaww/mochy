//go:build darwin || linux

package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/identity/local"
	titlesdomain "github.com/mochyai/mochy/internal/titles/domain"
)

func TestParseConfig(t *testing.T) {
	def := domain.DesktopTimings()
	short := domain.Timings{LivenessTTL: 3 * time.Second, DrainGrace: 4 * time.Second, DrainProbeDelay: 0}
	tests := []struct {
		name      string
		args      []string
		env       map[string]string
		want      config
		titlesOff bool
		wantErr   error
		anyErr    bool
	}{
		{name: "flags", args: []string{"--state-dir", "/s", "--listen", "127.0.0.1:9"},
			want: config{StateDir: "/s", Listen: "127.0.0.1:9", Timings: def}},
		{name: "state dir env", env: map[string]string{"MOCHY_STATE_DIR": "/e"},
			want: config{StateDir: "/e", Listen: "", Timings: def}},
		{name: "timing flags", args: []string{"--state-dir", "/s", "--lease-ttl=3s", "--drain-grace=4s", "--drain-probe-delay=0s"},
			want: config{StateDir: "/s", Listen: "", Timings: short}},
		{name: "timing env", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_LEASE_TTL": "3s",
			"MOCHY_DRAIN_GRACE": "4s", "MOCHY_DRAIN_PROBE_DELAY": "0s"},
			want: config{StateDir: "/s", Listen: "", Timings: short}},
		{name: "timing flag overrides env", args: []string{"--state-dir", "/s", "--drain-grace=10s"},
			env: map[string]string{"MOCHY_DRAIN_GRACE": "9s"},
			want: config{StateDir: "/s", Listen: "",
				Timings: domain.Timings{LivenessTTL: def.LivenessTTL, DrainGrace: 10 * time.Second, DrainProbeDelay: def.DrainProbeDelay}}},
		{name: "probe delay given", args: []string{"--state-dir", "/s", "--drain-probe-delay=2s"},
			want: config{StateDir: "/s", Timings: domain.Timings{LivenessTTL: def.LivenessTTL, DrainGrace: def.DrainGrace, DrainProbeDelay: 2 * time.Second}}},
		{name: "probe delay env", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_DRAIN_PROBE_DELAY": "3s"},
			want: config{StateDir: "/s", Timings: domain.Timings{LivenessTTL: def.LivenessTTL, DrainGrace: def.DrainGrace, DrainProbeDelay: 3 * time.Second}}},
		{name: "launch token env", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_LAUNCH_TOKEN": "tok"},
			want: config{StateDir: "/s", Listen: "", Timings: def, LaunchToken: "tok"}},
		{name: "bad duration env", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_LEASE_TTL": "later"}, anyErr: true},
		{name: "probe delay not below grace", args: []string{"--state-dir", "/s", "--drain-probe-delay=30s"},
			wantErr: domain.ErrInvalidConfig},
		{name: "lease ttl below minimum", args: []string{"--state-dir", "/s", "--lease-ttl=1ms"},
			wantErr: domain.ErrInvalidConfig},
		{name: "headless", args: []string{"--state-dir", "/s", "--headless"},
			want: config{StateDir: "/s", Timings: def, Headless: true}},
		{name: "memories dir env", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_MEMORIES_DIR": "/m"},
			want: config{StateDir: "/s", Timings: def, MemoriesDir: "/m"}},
		{name: "memories dir flag overrides env", args: []string{"--state-dir", "/s", "--memories-dir", "/m2"},
			env:  map[string]string{"MOCHY_MEMORIES_DIR": "/m1"},
			want: config{StateDir: "/s", Timings: def, MemoriesDir: "/m2"}},
		{name: "title summary env off", env: map[string]string{"MOCHY_STATE_DIR": "/s", "MOCHY_TITLE_SUMMARY": "off"},
			want: config{StateDir: "/s", Timings: def}, titlesOff: true},
		{name: "title summary flag overrides env", args: []string{"--state-dir", "/s", "--title-summary=on"},
			env:  map[string]string{"MOCHY_TITLE_SUMMARY": "off"},
			want: config{StateDir: "/s", Timings: def}},
		{name: "title summary invalid rejected", args: []string{"--state-dir", "/s", "--title-summary=maybe"},
			wantErr: domain.ErrInvalidConfig},
		{name: "positional argument", args: []string{"--state-dir", "/s", "extra"}, anyErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseConfig(tt.args, func(k string) string { return tt.env[k] }, io.Discard)
			switch {
			case tt.wantErr != nil:
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				return
			case tt.anyErr:
				if err == nil {
					t.Fatalf("err = nil, want an error (got %+v)", got)
				}
				return
			case err != nil:
				t.Fatalf("err = %v", err)
			}
			if !tt.titlesOff {
				tt.want.Titles = titlesdomain.DefaultConfig()
			}
			if got != tt.want {
				t.Errorf("got %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

// The desktop boots with the configured timings in its plan.
func TestNewDesktopCarriesTimings(t *testing.T) {
	tm := domain.Timings{LivenessTTL: 2 * time.Second, DrainGrace: 3 * time.Second, DrainProbeDelay: time.Second}
	d, err := newDesktop(config{StateDir: t.TempDir(), Listen: "127.0.0.1:0", Timings: tm}, procEnv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.in.Cfg.Timings != tm {
		t.Fatalf("boot timings = %+v, want %+v", d.in.Cfg.Timings, tm)
	}
}

// MOCHY_LAUNCH_TOKEN replaces the random launch token; a short one is refused.
func TestNewDesktopLaunchToken(t *testing.T) {
	given := strings.Repeat("t", local.MinTokenLen)
	tests := []struct {
		name, tok string
		wantErr   error
	}{
		{"random when unset", "", nil},
		{"given", given, nil},
		{"too short", "short", local.ErrWeakToken},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config{StateDir: t.TempDir(), Listen: "127.0.0.1:0", Timings: domain.DefaultTimings(), LaunchToken: tt.tok}
			d, err := newDesktop(cfg, procEnv, nil)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("newDesktop = %v, want %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			got := d.in.LaunchToken.Reveal()
			if got == "" || (tt.tok != "" && got != tt.tok) {
				t.Fatalf("launch token = %q, want %q", got, tt.tok)
			}
		})
	}
}

func TestDefaultStateDirLeavesTheClientsDirectory(t *testing.T) {
	base, err := os.UserConfigDir()
	if err != nil {
		t.Skip("no user config dir:", err)
	}
	none := func(string) string { return "" }
	if got, want := defaultStateDir(none), filepath.Join(base, "mochy", "desktop"); got != want {
		t.Fatalf("default state dir %q, want %q", got, want)
	}
	env := func(k string) string {
		if k == StateDirEnv {
			return "/x/state"
		}
		return ""
	}
	if got := defaultStateDir(env); got != "/x/state" {
		t.Fatalf("with %s set: %q", StateDirEnv, got)
	}
}
