package docker

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"

	"github.com/docker/docker/api/types"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/events"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/api/types/network"
	"github.com/docker/docker/api/types/system"
	"github.com/docker/docker/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"

	"github.com/mochyai/mochy/internal/execenv"
)

// Gate makes every Provider made by Peer see the daemon down while closed,
// as a daemon that refuses connections.
type Gate struct{ down atomic.Bool }

func (g *Gate) Down() { g.down.Store(true) }
func (g *Gate) Up()   { g.down.Store(false) }

// Peer is another Provider on p's daemon, a second server process, whose
// calls go through g.
func Peer(p *Provider, g *Gate) *Provider {
	return newProvider(gated{api: p.cli, g: g}, p.cfg, p.log)
}

// Restart restarts ref's container at once, its processes killed.
func Restart(ctx context.Context, p *Provider, ref execenv.Ref) error {
	timeout := 0
	return p.cli.(interface {
		ContainerRestart(ctx context.Context, id string, options container.StopOptions) error
	}).ContainerRestart(ctx, ref.Handle, container.StopOptions{Timeout: &timeout})
}

// Exec runs argv in ref's container to completion, for checks from outside
// the contract.
func Exec(ctx context.Context, p *Provider, ref execenv.Ref, argv ...string) (string, int, error) {
	r, err := p.helper(ctx, ref.Handle, argv, nil)
	return string(r.stdout) + string(r.stderr), r.code, err
}

// Process scripts for exercising exact interleavings in a real container.
const (
	RunnerScript  = runnerScript
	RootScript    = rootScript
	ReleaseScript = releaseScript
)

// RecordOf is key's record directory in the container.
func RecordOf(key execenv.StartKey) string { return rec(key) }

var errDown = &net.OpError{Op: "dial", Net: "unix", Err: net.ErrClosed}

type gated struct {
	api
	g *Gate
}

func (c gated) check() error {
	if c.g.down.Load() {
		return errDown
	}
	return nil
}

func (c gated) ContainerExecInspect(ctx context.Context, id string) (container.ExecInspect, error) {
	if err := c.check(); err != nil {
		return container.ExecInspect{}, err
	}
	return c.api.ContainerExecInspect(ctx, id)
}

func (c gated) Events(ctx context.Context, o events.ListOptions) (<-chan events.Message, <-chan error) {
	if err := c.check(); err != nil {
		errs := make(chan error, 1)
		errs <- err
		return nil, errs
	}
	return c.api.Events(ctx, o)
}

func (c gated) ContainerCreate(ctx context.Context, cfg *container.Config, h *container.HostConfig, n *network.NetworkingConfig, pl *ocispec.Platform, name string) (container.CreateResponse, error) {
	if err := c.check(); err != nil {
		return container.CreateResponse{}, err
	}
	return c.api.ContainerCreate(ctx, cfg, h, n, pl, name)
}

func (c gated) Info(ctx context.Context) (system.Info, error) {
	if err := c.check(); err != nil {
		return system.Info{}, err
	}
	return c.api.Info(ctx)
}

func (c gated) ContainerStart(ctx context.Context, id string, o container.StartOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerStart(ctx, id, o)
}

func (c gated) ContainerStop(ctx context.Context, id string, o container.StopOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerStop(ctx, id, o)
}

func (c gated) ContainerUnpause(ctx context.Context, id string) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerUnpause(ctx, id)
}

func (c gated) ContainerInspect(ctx context.Context, id string) (container.InspectResponse, error) {
	if err := c.check(); err != nil {
		return container.InspectResponse{}, err
	}
	return c.api.ContainerInspect(ctx, id)
}

func (c gated) ContainerRemove(ctx context.Context, id string, o container.RemoveOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerRemove(ctx, id, o)
}

func (c gated) ContainerList(ctx context.Context, o container.ListOptions) ([]container.Summary, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.api.ContainerList(ctx, o)
}

func (c gated) ContainerExecCreate(ctx context.Context, id string, o container.ExecOptions) (container.ExecCreateResponse, error) {
	if err := c.check(); err != nil {
		return container.ExecCreateResponse{}, err
	}
	return c.api.ContainerExecCreate(ctx, id, o)
}

func (c gated) ContainerExecStart(ctx context.Context, id string, o container.ExecStartOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerExecStart(ctx, id, o)
}

func (c gated) ContainerExecAttach(ctx context.Context, id string, o container.ExecAttachOptions) (types.HijackedResponse, error) {
	if err := c.check(); err != nil {
		return types.HijackedResponse{}, err
	}
	return c.api.ContainerExecAttach(ctx, id, o)
}

func (c gated) ContainerExecResize(ctx context.Context, id string, o container.ResizeOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ContainerExecResize(ctx, id, o)
}

func (c gated) ContainerStatPath(ctx context.Context, id, path string) (container.PathStat, error) {
	if err := c.check(); err != nil {
		return container.PathStat{}, err
	}
	return c.api.ContainerStatPath(ctx, id, path)
}

func (c gated) CopyFromContainer(ctx context.Context, id, path string) (io.ReadCloser, container.PathStat, error) {
	if err := c.check(); err != nil {
		return nil, container.PathStat{}, err
	}
	return c.api.CopyFromContainer(ctx, id, path)
}

func (c gated) CopyToContainer(ctx context.Context, id, path string, r io.Reader, o container.CopyToContainerOptions) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.CopyToContainer(ctx, id, path, r, o)
}

func (c gated) ImageInspect(ctx context.Context, img string, o ...client.ImageInspectOption) (image.InspectResponse, error) {
	if err := c.check(); err != nil {
		return image.InspectResponse{}, err
	}
	return c.api.ImageInspect(ctx, img, o...)
}

func (c gated) ImagePull(ctx context.Context, ref string, o image.PullOptions) (io.ReadCloser, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	return c.api.ImagePull(ctx, ref, o)
}

func (c gated) NetworkCreate(ctx context.Context, name string, o network.CreateOptions) (network.CreateResponse, error) {
	if err := c.check(); err != nil {
		return network.CreateResponse{}, err
	}
	return c.api.NetworkCreate(ctx, name, o)
}

func (c gated) NetworkInspect(ctx context.Context, id string, o network.InspectOptions) (network.Inspect, error) {
	if err := c.check(); err != nil {
		return network.Inspect{}, err
	}
	return c.api.NetworkInspect(ctx, id, o)
}

func (c gated) NetworkRemove(ctx context.Context, id string) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.NetworkRemove(ctx, id)
}

func (c gated) VolumeRemove(ctx context.Context, volumeID string, force bool) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.VolumeRemove(ctx, volumeID, force)
}

func (c gated) ready(ctx context.Context) error {
	if err := c.check(); err != nil {
		return err
	}
	return c.api.ready(ctx)
}

// Close is a peer's: the client belongs to the Provider Peer was made from.
func (c gated) Close() error { return nil }

// ExecEnded reports whether the runner exec key's record names has ended,
// as dockerd sees it.
func ExecEnded(ctx context.Context, p *Provider, ref execenv.Ref, key execenv.StartKey) (bool, error) {
	r, err := p.helper(ctx, ref.Handle, []string{"cat", rec(key) + "/exec"}, nil)
	if err != nil {
		return false, err
	}
	id := strings.TrimSpace(string(r.stdout))
	if r.code != 0 || id == "" {
		return false, fmt.Errorf("no exec recorded for %s: %s", key, r.stderr)
	}
	ins, err := p.cli.ContainerExecInspect(ctx, id)
	if err != nil {
		return false, err
	}
	return execEnded(ins), nil
}

// Stop stops ref's container at once.
func Stop(ctx context.Context, p *Provider, ref execenv.Ref) error {
	timeout := 0
	return p.cli.(interface {
		ContainerStop(ctx context.Context, id string, options container.StopOptions) error
	}).ContainerStop(ctx, ref.Handle, container.StopOptions{Timeout: &timeout})
}
