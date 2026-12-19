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
	titlesdomain "github.com/mochyai/mochy/internal/titles/domain"
)

// StateDirEnv overrides the default state directory.
const StateDirEnv = "MOCHY_STATE_DIR"

// ModelCatalogURLEnv overrides the remote built-in models.json URL.
const ModelCatalogURLEnv = "MOCHY_MODEL_CATALOG_URL"

// LaunchTokenEnv, when set, is the launch token instead of a random one.
const LaunchTokenEnv = "MOCHY_LAUNCH_TOKEN"

// SkillsDirsEnv overrides the default local skill directory (~/.agents/skills).
const SkillsDirsEnv = "SKILLS_DIRS"

// MemoriesDirEnv overrides the default local memory directory (~/.agents/memories).
const MemoriesDirEnv = "MOCHY_MEMORIES_DIR"

// TitleSummaryEnv controls background session title summarization ("on"/"off").
const TitleSummaryEnv = "MOCHY_TITLE_SUMMARY"

// config is the parsed command line.
type config struct {
	StateDir string
	// Listen empty is this install's own port (domain.DesktopListen), or
	// any free one when that is taken.
	Listen      string
	Timings     domain.Timings
	LaunchToken string
	// SkillsDirs is comma-separated local skill directories; empty defaults
	// to ~/.agents/skills at boot.
	SkillsDirs string
	// MemoriesDir is the local memory directory; empty defaults to
	// ~/.agents/memories at boot.
	MemoriesDir string
	// ModelCatalogURL is the remote models.json URL for live preset updates;
	// empty disables remote sync (e.g. in tests or when configured as "off").
	ModelCatalogURL string
	// Titles controls background session title summarization.
	Titles titlesdomain.Config
	// Headless serves without windows, as tests and scripted runs do.
	Headless bool
}

// parseConfig reads the flags; the state dir and the timings default to
// their MOCHY_* environment variables.
func parseConfig(args []string, getenv func(string) string, stderr io.Writer) (config, error) {
	fs := flag.NewFlagSet("desktop", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", defaultStateDir(getenv), "state directory (env "+StateDirEnv+")")
	listen := fs.String("listen", "", "loopback address to listen on (default: this install's own port, or any free one when it is taken)")
	skillsDirs := fs.String("skills-dirs", getenv(SkillsDirsEnv), "comma-separated local skill directories (env "+SkillsDirsEnv+"; default: ~/.agents/skills)")
	memoriesDir := fs.String("memories-dir", getenv(MemoriesDirEnv), "local memory directory (env "+MemoriesDirEnv+"; default: ~/.agents/memories)")
	modelCatalogURL := fs.String("model-catalog-url", getenv(ModelCatalogURLEnv), "remote models.json URL for live preset updates (env "+ModelCatalogURLEnv+"; empty uses default, 'off' disables)")
	titleSummary := fs.String("title-summary", getenv(TitleSummaryEnv), "background session title summarization (env "+TitleSummaryEnv+"; empty or 'on' enables, 'off' disables)")
	headless := fs.Bool("headless", false, "serve without windows")
	t := domain.DesktopTimings()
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
	if err := t.Validate(); err != nil {
		return config{}, err
	}
	titlesEnabled, err := titlesdomain.ParseEnabled(*titleSummary)
	if err != nil {
		return config{}, fmt.Errorf("%w: %w", domain.ErrInvalidConfig, err)
	}
	return config{
		StateDir:        *stateDir,
		Listen:          *listen,
		Timings:         t,
		LaunchToken:     getenv(LaunchTokenEnv),
		SkillsDirs:      *skillsDirs,
		MemoriesDir:     *memoriesDir,
		ModelCatalogURL: *modelCatalogURL,
		Titles:          titlesdomain.Config{Enabled: titlesEnabled},
		Headless:        *headless,
	}, nil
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
