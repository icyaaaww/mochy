//go:build darwin || linux

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
)

// StateDirEnv overrides the default state directory.
const StateDirEnv = "MOCHY_STATE_DIR"

// LaunchTokenEnv, when set, is the launch token instead of a random one.
const LaunchTokenEnv = "MOCHY_LAUNCH_TOKEN"

// config is the parsed command line.
type config struct {
	StateDir    string
	Listen      string
	Timings     domain.Timings
	LaunchToken string
}

// parseConfig reads the flags; the state dir and the timings default to
// their MOCHY_* environment variables.
func parseConfig(args []string, getenv func(string) string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", defaultStateDir(getenv), "state directory (env "+StateDirEnv+")")
	listen := fs.String("listen", "127.0.0.1:0", "loopback address to listen on")
	t := domain.DefaultTimings()
	for _, f := range []struct {
		name, env, usage string
		v                *time.Duration
	}{
		{"lease-ttl", "MOCHY_LEASE_TTL", "TTL of this process's liveness row: a crash is taken over once it lapses; renewed every TTL/3", &t.LivenessTTL},
		{"drain-grace", "MOCHY_DRAIN_GRACE", "how long a drain may take before it stops at the deadline", &t.DrainGrace},
		{"drain-probe-delay", "MOCHY_DRAIN_PROBE_DELAY", "not-ready wait at the start of the drain grace", &t.DrainProbeDelay},
	} {
		if v := getenv(f.env); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil {
				return config{}, fmt.Errorf("desktop: %s: %w", f.env, err)
			}
			*f.v = d
		}
		fs.DurationVar(f.v, f.name, *f.v, f.usage+" (env "+f.env+")")
	}
	if err := fs.Parse(args); err != nil {
		return config{}, err
	}
	if fs.NArg() > 0 {
		return config{}, fmt.Errorf("desktop: unexpected arguments %q", fs.Args())
	}
	probeSet := getenv("MOCHY_DRAIN_PROBE_DELAY") != ""
	fs.Visit(func(f *flag.Flag) { probeSet = probeSet || f.Name == "drain-probe-delay" })
	t = t.FitProbeDelay(probeSet)
	if err := t.Validate(); err != nil {
		return config{}, err
	}
	return config{StateDir: *stateDir, Listen: *listen, Timings: t, LaunchToken: getenv(LaunchTokenEnv)}, nil
}

// defaultStateDir is UserConfigDir/mochy/desktop: the user's-machine client
// (cmd/mochy) keeps its pairing in UserConfigDir/mochy, so a desktop reset
// that removes its own directory leaves the pairing alone.
func defaultStateDir(getenv func(string) string) string {
	if v := getenv(StateDirEnv); v != "" {
		return v
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "mochy", "desktop")
	}
	return ".mochy"
}
