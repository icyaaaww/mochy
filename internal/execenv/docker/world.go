package docker

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/api/types/filters"
	"github.com/docker/docker/api/types/image"

	"github.com/mochyai/mochy/internal/execenv"
)

// containerName is the deterministic name of key's container, so
// concurrent and cross-process Ensures converge on one container: the
// daemon refuses a second container of the same name.
func (p *Provider) containerName(key execenv.WorldKey) string {
	sum := sha256.Sum256([]byte(key))
	return p.cfg.LabelPrefix + "-world-" + hex.EncodeToString(sum[:12])
}

// Ensure returns key's container, creating it when there is none and
// starting it when it stopped. A container of another owner, or one with
// no owner label, is ErrNotFound and is left alone. A container that
// keeps failing to start is replaced, so Ensure is also how a broken world
// heals; the replacement has a new Ref. Concurrent callers converge: the
// daemon refuses a second container of the same name, and a start that
// races another start is judged by inspecting again.
func (p *Provider) Ensure(ctx context.Context, key execenv.WorldKey, spec execenv.Spec) (execenv.Ref, error) {
	if spec.Owner == "" {
		return execenv.Ref{}, fmt.Errorf("%w: no owner", execenv.ErrNotFound)
	}
	if err := p.cli.ready(ctx); err != nil {
		return execenv.Ref{}, classify(err)
	}
	name := p.containerName(key)
	var startErr error
	for attempt := range ensureAttempts {
		if attempt > 0 {
			if err := napCtx(ctx, time.Duration(attempt)*100*time.Millisecond); err != nil {
				return execenv.Ref{}, err
			}
		}
		c, err := p.cli.ContainerInspect(ctx, name)
		switch {
		case cerrdefs.IsNotFound(err):
			if err := p.create(ctx, name, key, spec); err != nil && !cerrdefs.IsConflict(err) {
				return execenv.Ref{}, classify(err)
			}
			continue // created, or another caller created it first
		case err != nil:
			return execenv.Ref{}, classify(err)
		case c.Config == nil || c.Config.Labels[p.ownerLabel()] != string(spec.Owner):
			return execenv.Ref{}, fmt.Errorf("%w: world %s belongs to another owner", execenv.ErrNotFound, key)
		}
		ref := execenv.Ref{Provider: p.id, Handle: c.ID}
		switch c.State.Status {
		case "running":
			return ref, nil
		case "created", "exited":
			if startErr = p.cli.ContainerStart(ctx, c.ID, container.StartOptions{}); startErr == nil {
				return ref, nil
			}
			if attempt < ensureAttempts/2 {
				continue // perhaps another caller's start or removal; look again
			}
		case "dead":
		default: // restarting, removing, paused: another hand is on it
			continue
		}
		p.log.WarnContext(ctx, "docker: world does not start, replacing it", "container", c.ID, "state", c.State.Status, "err", startErr)
		if err := p.cli.ContainerRemove(ctx, c.ID, container.RemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
			return execenv.Ref{}, classify(err)
		}
		p.forget(c.ID)
	}
	return execenv.Ref{}, fmt.Errorf("%w: world %s did not settle: %v", execenv.ErrUnavailable, key, startErr)
}

// ensureAttempts bounds Ensure's inspections; the pauses between them add
// up to a few seconds.
const ensureAttempts = 8

func napCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// create creates name's container and starts it; a name taken meanwhile
// is cerrdefs.IsConflict, which Ensure reads as another caller's container.
// A container that does not start stays for Ensure to judge.
func (p *Provider) create(ctx context.Context, name string, key execenv.WorldKey, spec execenv.Spec) error {
	img := spec.Image
	if img == "" {
		img = p.cfg.Image
	}
	if err := p.pull(ctx, img); err != nil {
		return fmt.Errorf("docker: pull %s: %w", img, err)
	}
	pids := p.cfg.PidsLimit
	resp, err := p.cli.ContainerCreate(ctx, &container.Config{
		Image:      img,
		Cmd:        []string{"sleep", "infinity"},
		WorkingDir: p.cfg.WorkDir,
		Labels: map[string]string{
			p.ownerLabel(): string(spec.Owner), p.worldLabel(): string(spec.Label), p.keyLabel(): string(key),
		},
	}, &container.HostConfig{
		Resources:   container.Resources{Memory: p.cfg.MemoryBytes, NanoCPUs: p.cfg.NanoCPUs, PidsLimit: &pids},
		NetworkMode: container.NetworkMode(p.cfg.NetworkMode),
	}, nil, nil, name)
	if err != nil {
		return err
	}
	if err := p.cli.ContainerStart(ctx, resp.ID, container.StartOptions{}); err != nil {
		p.log.WarnContext(ctx, "docker: a new world did not start", "container", resp.ID, "err", err)
	}
	return nil
}

func (p *Provider) pull(ctx context.Context, img string) error {
	switch p.cfg.PullPolicy {
	case PullNever:
		return nil
	case PullIfNotPresent:
		if _, err := p.cli.ImageInspect(ctx, img); err == nil {
			return nil
		}
	}
	p.log.InfoContext(ctx, "docker: pulling image", "image", img)
	rc, err := p.cli.ImagePull(ctx, img, image.PullOptions{})
	if err != nil {
		return err
	}
	defer rc.Close()
	_, err = io.Copy(io.Discard, rc)
	return err
}

// container inspects ref's container: a different provider, a missing
// container, one whose ID is not ref's (a later incarnation under the same
// name) and one without the owner label (not this backend's) are
// ErrNotFound. Whether the caller may use it is environment's rule.
func (p *Provider) container(ctx context.Context, ref execenv.Ref) (container.InspectResponse, error) {
	if ref.Provider != p.id || len(ref.Handle) < 12 {
		return container.InspectResponse{}, fmt.Errorf("%w: ref %v", execenv.ErrNotFound, ref)
	}
	if err := p.cli.ready(ctx); err != nil {
		return container.InspectResponse{}, classify(err)
	}
	c, err := p.cli.ContainerInspect(ctx, ref.Handle)
	if cerrdefs.IsNotFound(err) {
		return c, fmt.Errorf("%w: world %s", execenv.ErrNotFound, ref.Handle)
	}
	if err != nil {
		return c, classify(err)
	}
	if !strings.HasPrefix(c.ID, ref.Handle) || c.Config == nil || !hasKey(c.Config.Labels, p.ownerLabel()) {
		return c, fmt.Errorf("%w: world %s", execenv.ErrNotFound, ref.Handle)
	}
	return c, nil
}

func (p *Provider) Inspect(ctx context.Context, ref execenv.Ref) (execenv.Status, error) {
	c, err := p.container(ctx, ref)
	if err != nil {
		return execenv.Status{}, err
	}
	return execenv.Status{Alive: c.State.Running, RootOwned: true}, nil
}

// List is the containers labelled with label, by Ref.
func (p *Provider) List(ctx context.Context, label execenv.Label) ([]execenv.Ref, error) {
	if err := p.cli.ready(ctx); err != nil {
		return nil, classify(err)
	}
	cs, err := p.cli.ContainerList(ctx, container.ListOptions{All: true, Filters: filters.NewArgs(
		filters.Arg("label", p.worldLabel()+"="+string(label)), filters.Arg("label", p.keyLabel()))})
	if err != nil {
		return nil, classify(err)
	}
	refs := make([]execenv.Ref, 0, len(cs))
	for _, c := range cs {
		refs = append(refs, execenv.Ref{Provider: p.id, Handle: c.ID})
	}
	slices.SortFunc(refs, func(a, b execenv.Ref) int { return strings.Compare(a.Handle, b.Handle) })
	return refs, nil
}

// Destroy removes the container and so everything it ran.
func (p *Provider) Destroy(ctx context.Context, ref execenv.Ref) error {
	c, err := p.container(ctx, ref)
	if errors.Is(err, execenv.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := p.cli.ContainerRemove(ctx, c.ID, container.RemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
		return classify(err)
	}
	p.forget(c.ID)
	return nil
}

func (p *Provider) Open(ctx context.Context, ref execenv.Ref) (execenv.World, error) {
	c, err := p.container(ctx, ref)
	if err != nil {
		return nil, err
	}
	return &world{p: p, id: c.ID, ref: execenv.Ref{Provider: p.id, Handle: c.ID}}, nil
}

func (p *Provider) AttachTerminal(ctx context.Context, ref execenv.Ref, t execenv.TermSpec) (execenv.Terminal, error) {
	c, err := p.container(ctx, ref)
	if err != nil {
		return nil, err
	}
	return p.attachTerminal(ctx, c.ID, t)
}

// containerState caches what a container's first use probes. Each lock is
// held across its probe, so concurrent first uses probe once.
type containerState struct {
	mu      sync.Mutex
	probed  bool
	workDir string
	shell   string // bash, zsh or sh; empty when the container has none
}

func (p *Provider) stateOf(cid string) *containerState {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state[cid]
	if s == nil {
		s = &containerState{}
		p.state[cid] = s
	}
	return s
}

// forget drops what was cached of a removed container.
func (p *Provider) forget(cid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.state, cid)
	for k, t := range p.ttys {
		if k.cid == cid {
			t.close()
			delete(p.ttys, k)
		}
	}
}

// probe reads the container's work dir and shell once: the work dir is
// the configured one, else $HOME, else the image's, else /; the shell is
// the first of the image's own family (zsh-first when $SHELL is zsh,
// bash-first otherwise) that the container has.
func (p *Provider) probe(ctx context.Context, cid string) (workDir, shell string, err error) {
	s := p.stateOf(cid)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.probed {
		return s.workDir, s.shell, nil
	}
	r, err := p.sh(ctx, cid, probeScript, nil)
	if err != nil {
		return "", "", err
	}
	lines := strings.Split(strings.TrimRight(string(r.stdout), "\n"), "\n")
	for len(lines) < 2 {
		lines = append(lines, "")
	}
	home, defShell, found := strings.TrimSpace(lines[0]), lines[1], lines[2:]
	s.workDir = p.cfg.WorkDir
	if s.workDir == "" && strings.HasPrefix(home, "/") {
		s.workDir = home
	}
	if s.workDir == "" {
		c, err := p.cli.ContainerInspect(ctx, cid)
		if err != nil {
			return "", "", classify(err)
		}
		if c.Config != nil && strings.HasPrefix(c.Config.WorkingDir, "/") {
			s.workDir = c.Config.WorkingDir
		}
	}
	if s.workDir == "" {
		s.workDir = "/"
	}
	order := []string{"bash", "zsh", "sh"}
	if strings.Contains(defShell, "zsh") {
		order = []string{"zsh", "bash", "sh"}
	}
	for _, sh := range order {
		if slices.Contains(found, sh) {
			s.shell = sh
			break
		}
	}
	s.probed = true
	return s.workDir, s.shell, nil
}

func hasKey(m map[string]string, k string) bool {
	_, ok := m[k]
	return ok
}
