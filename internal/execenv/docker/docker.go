// Package docker is the execenv provider whose worlds are Docker
// containers, the sandbox of the single-server form. A container is
// created per WorldKey under a deterministic name, labelled with its owner
// and Label; its processes run under a shell shim inside the container
// whose records (claim, pids, output, seal) live in the container itself,
// so any server process, a restarted one included, reads the same facts.
package docker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/client"

	"github.com/mochyai/mochy/internal/execenv"
)

// Image pull policies.
const (
	PullIfNotPresent = "if-not-present"
	PullAlways       = "always"
	PullNever        = "never"
)

// Config is the backend's settings; a zero field takes the old runner's
// default (internal/infra/sandbox/docker/option.go defaultConfig).
type Config struct {
	// Provider is the Ref.Provider this backend answers to.
	Provider    string
	LabelPrefix string
	Image       string
	MemoryBytes int64
	NanoCPUs    int64
	PidsLimit   int64
	// TaskTimeout bounds one helper command the backend runs for a file
	// operation when the caller set no deadline of its own.
	TaskTimeout time.Duration
	// MaxOutputBytes caps what a helper command's output keeps.
	MaxOutputBytes int
	PullPolicy     string
	// WorkDir overrides the per-container work dir ($HOME, else the
	// image's, else /).
	WorkDir string
	// NetworkMode is empty for Docker's default (bridge).
	NetworkMode string
}

// Defaults are the old runner's defaults.
var Defaults = Config{
	Provider:       "docker",
	LabelPrefix:    "devops",
	Image:          "ghcr.io/vickko/alpine-toolbox:latest",
	MemoryBytes:    512 << 20,
	NanoCPUs:       500_000_000,
	PidsLimit:      512,
	TaskTimeout:    60 * time.Second,
	MaxOutputBytes: 16 << 20,
	PullPolicy:     PullIfNotPresent,
}

func (c Config) withDefaults() Config {
	d := Defaults
	pick := func(v, def string) string {
		if v == "" {
			return def
		}
		return v
	}
	c.Provider, c.LabelPrefix, c.Image = pick(c.Provider, d.Provider), pick(c.LabelPrefix, d.LabelPrefix), pick(c.Image, d.Image)
	c.PullPolicy = pick(c.PullPolicy, d.PullPolicy)
	for v, def := range map[*int64]int64{&c.MemoryBytes: d.MemoryBytes, &c.NanoCPUs: d.NanoCPUs, &c.PidsLimit: d.PidsLimit} {
		if *v <= 0 {
			*v = def
		}
	}
	if c.TaskTimeout <= 0 {
		c.TaskTimeout = d.TaskTimeout
	}
	if c.MaxOutputBytes <= 0 {
		c.MaxOutputBytes = d.MaxOutputBytes
	}
	return c
}

// Validate refuses settings the backend cannot run with.
func (c Config) Validate() error {
	switch c.PullPolicy {
	case "", PullIfNotPresent, PullAlways, PullNever:
	default:
		return fmt.Errorf("docker: image pull policy %q (want %s, %s or %s)", c.PullPolicy, PullIfNotPresent, PullAlways, PullNever)
	}
	if c.WorkDir != "" && !strings.HasPrefix(c.WorkDir, "/") {
		return fmt.Errorf("docker: work dir %q is not absolute", c.WorkDir)
	}
	return nil
}

// Provider implements execenv.Provisioner on one Docker daemon. It holds
// no state a peer needs: per-container probes are caches, and the only
// thing it keeps alone is a terminal process's attach connection.
type Provider struct {
	id  string
	cli api
	cfg Config
	log *slog.Logger

	mu    sync.Mutex
	state map[string]*containerState // by container ID
	ttys  map[ttyKey]*ttyProc
}

var _ execenv.Provisioner = (*Provider)(nil)

// New makes a client of the daemon the environment or the active Docker
// CLI context names. It does not connect: Ping, or the first call, does
// and negotiates the API version; a daemon that comes up later is used
// then.
func New(cfg Config, log *slog.Logger) (*Provider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts := []client.Opt{client.FromEnv}
	if host := resolveDockerHost(); host != "" {
		log.Info("docker: using the host of the CLI context", "host", host)
		opts = append([]client.Opt{client.WithHost(host)}, opts...)
	}
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("docker: client: %w", err)
	}
	return newProvider(&negotiated{Client: cli}, cfg, log), nil
}

// Ping asks the daemon whether it answers, and negotiates the API version
// with it.
func (p *Provider) Ping(ctx context.Context) error {
	if err := p.cli.ready(ctx); err != nil {
		return fmt.Errorf("docker: ping daemon: %w", classify(err))
	}
	return nil
}

func newProvider(cli api, cfg Config, log *slog.Logger) *Provider {
	cfg = cfg.withDefaults()
	return &Provider{id: cfg.Provider, cli: cli, cfg: cfg, log: log,
		state: map[string]*containerState{}, ttys: map[ttyKey]*ttyProc{}}
}

// Close releases the client.
func (p *Provider) Close() error { return p.cli.Close() }

func (p *Provider) label(name string) string { return p.cfg.LabelPrefix + "." + name }

// The container labels: the owner under the old runner's key; the
// caller's Label under the old runner's tree key, which environment fills
// with the tree as the old runner did; and the WorldKey Ensure made the
// container for. A container with the owner key (its value may be empty,
// as the old runner's were without auth) is this backend's.
func (p *Provider) ownerLabel() string { return p.label("user_id") }
func (p *Provider) worldLabel() string { return p.label("tree_id") }
func (p *Provider) keyLabel() string   { return p.label("key") }

// withTaskTimeout bounds ctx by TaskTimeout only when the caller set no
// deadline, so an explicit per-call limit can extend past the default.
func (p *Provider) withTaskTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok || p.cfg.TaskTimeout <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, p.cfg.TaskTimeout)
}

// classify maps a daemon error onto the seam: a missing container is
// ErrNotFound, a daemon that cannot be reached or a container that is not
// running is ErrUnavailable; ctx errors pass through.
func classify(err error) error {
	var op *net.OpError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case client.IsErrConnectionFailed(err), cerrdefs.IsUnavailable(err), errors.As(err, &op):
		return fmt.Errorf("%w: %v", execenv.ErrUnavailable, err)
	case cerrdefs.IsNotFound(err) && isNoContainer(err):
		return fmt.Errorf("%w: %v", execenv.ErrNotFound, err)
	case notRunning(err):
		return fmt.Errorf("%w: %v", execenv.ErrUnavailable, err)
	}
	return err
}

func isNoContainer(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "no such container")
}

func notRunning(err error) bool {
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "is not running") || strings.Contains(m, "is paused") || strings.Contains(m, "is restarting")
}

// gone reports a container that no longer exists or no longer runs, after
// which a cleanup has nothing left to stop.
func gone(err error) bool {
	return err != nil && (errors.Is(err, execenv.ErrNotFound) || isNoContainer(err) || notRunning(err))
}
