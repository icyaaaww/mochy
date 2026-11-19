package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
)

var (
	// ErrSandboxNotRunning: the world exists but does not run, so it has
	// no file browser, terminal or upload (the old container_not_running).
	ErrSandboxNotRunning = errors.New("container is not running")
	// ErrTerminalLimit: too many terminals are open (the old 429).
	ErrTerminalLimit = errors.New("too many active terminal sessions")
)

// Environment is one entry of the user's environment list: a sandbox world
// or one of their machines, exactly one of the two set.
type Environment struct {
	Sandbox *SandboxView
	Machine *machinedomain.StatusView
}

// UserEnvironments are the user's own paths onto their environments (the
// old /v1/containers routes): not confined to one conversation, so the
// tree half of the access rule does not apply. Machines are listed and
// described; browsing, the terminal and uploads reach sandbox worlds only.
type UserEnvironments struct {
	sb     *Sandboxes // nil without a sandbox
	status MachineStatus
}

func NewUserEnvironments(sb *Sandboxes, s MachineStatus) *UserEnvironments {
	return &UserEnvironments{sb: sb, status: s}
}

func (u *UserEnvironments) scope(p kernel.Principal) domain.SandboxScope {
	return domain.SandboxScope{Auth: u.sb.plan.Auth, Owner: p.Owner}
}

// List is p's sandbox worlds, then p's machines (revoked ones left out).
func (u *UserEnvironments) List(ctx context.Context, p kernel.Principal) ([]Environment, error) {
	var out []Environment
	if u.sb != nil {
		ds, err := u.sb.inv.Owned(ctx, p.Owner)
		if err != nil {
			return nil, err
		}
		for _, d := range ds {
			v := viewOf(d)
			out = append(out, Environment{Sandbox: &v})
		}
	}
	ms, err := u.status.ListMachines(ctx, p)
	if err != nil {
		return nil, err
	}
	for i := range ms {
		if ms[i].Presence != machinedomain.PresenceRevoked {
			out = append(out, Environment{Machine: &ms[i]})
		}
	}
	return out, nil
}

// Get is p's environment id: one of p's machines, else a sandbox world.
func (u *UserEnvironments) Get(ctx context.Context, p kernel.Principal, id string) (Environment, error) {
	st, err := ownedStatus(ctx, u.status, p.Owner, kernel.MachineID(id))
	if err == nil {
		return Environment{Machine: &st}, nil
	}
	if !errors.Is(err, ErrUnknownEnvironment) {
		return Environment{}, err
	}
	if u.sb == nil {
		return Environment{}, err
	}
	v, err := u.sb.describe(ctx, u.scope(p), id)
	if err != nil {
		return Environment{}, err
	}
	return Environment{Sandbox: &v}, nil
}

// running is p's sandbox world id, which must run; a machine is
// execenv.ErrUnsupported (the old file_browser_unavailable).
func (u *UserEnvironments) running(ctx context.Context, p kernel.Principal, id string) (SandboxView, error) {
	env, err := u.Get(ctx, p, id)
	switch {
	case err != nil:
		return SandboxView{}, err
	case env.Machine != nil:
		return SandboxView{}, fmt.Errorf("%w: a machine has no server-side file browser or terminal", execenv.ErrUnsupported)
	case !env.Sandbox.Running():
		return SandboxView{}, ErrSandboxNotRunning
	}
	return *env.Sandbox, nil
}

// Browser is p's running sandbox world id's file browser.
func (u *UserEnvironments) Browser(ctx context.Context, p kernel.Principal, id string) (execenv.Browser, error) {
	v, err := u.running(ctx, p, id)
	if err != nil {
		return nil, err
	}
	w, err := u.sb.p.Open(ctx, v.ref)
	if err != nil {
		return nil, err
	}
	b, ok := w.(execenv.Browser)
	if !ok {
		return nil, fmt.Errorf("%w: file browser", execenv.ErrUnsupported)
	}
	return b, nil
}

// OpenTerminal opens a terminal on p's running sandbox world id within the
// limits; release frees its place once the terminal is closed. The
// handler calls it before upgrading the connection, so a refusal is a
// plain HTTP answer.
func (u *UserEnvironments) OpenTerminal(ctx context.Context, p kernel.Principal, id string, rows, cols uint16) (execenv.Terminal, func(), error) {
	v, err := u.running(ctx, p, id)
	if err != nil {
		return nil, nil, err
	}
	release, err := u.sb.limits.acquire(string(p.Owner), v.ref.Handle)
	if err != nil {
		return nil, nil, err
	}
	t, err := u.sb.p.AttachTerminal(ctx, v.ref, execenv.TermSpec{Rows: rows, Cols: cols})
	if err != nil {
		release()
		return nil, nil, err
	}
	return t, release, nil
}

// uploadedFile is an upload's name when nothing is left of its own.
const uploadedFile = "uploaded_file"

// Upload writes data as name in the work dir of p's running sandbox world
// id, replacing a file of that name, and returns the file's name and
// path. The name is sanitized as the old upload's was.
func (u *UserEnvironments) Upload(ctx context.Context, p kernel.Principal, id, name string, data io.Reader) (string, string, error) {
	name = filesdomain.CleanName(name)
	if name == "" {
		name = uploadedFile
	}
	v, err := u.running(ctx, p, id)
	if err != nil {
		return "", "", err
	}
	w, err := u.sb.p.Open(ctx, v.ref)
	if err != nil {
		return "", "", err
	}
	t, err := w.FS().Resolve(ctx, name)
	if err != nil {
		return "", "", err
	}
	b, err := io.ReadAll(data)
	if err != nil {
		return "", "", err
	}
	if _, err := w.FS().Write(ctx, t, b, execenv.Any()); err != nil {
		return "", "", err
	}
	return name, t.Path, nil
}

// The old terminal limits: per user, per world and in all.
const (
	terminalsPerOwner = 3
	terminalsPerWorld = 2
	terminalsInAll    = 100
)

// TerminalLimits counts the open terminals of this process, as the old
// server counted its own.
type TerminalLimits struct {
	mu     sync.Mutex
	owners map[string]int
	worlds map[string]int
	inAll  int
}

func NewTerminalLimits() *TerminalLimits {
	return &TerminalLimits{owners: map[string]int{}, worlds: map[string]int{}}
}

// acquire takes a place for owner's terminal on world; release, called
// once or more, frees it.
func (l *TerminalLimits) acquire(owner, world string) (func(), error) {
	if owner == "" {
		owner = "anonymous"
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inAll >= terminalsInAll || l.owners[owner] >= terminalsPerOwner || l.worlds[world] >= terminalsPerWorld {
		return nil, ErrTerminalLimit
	}
	l.inAll++
	l.owners[owner]++
	l.worlds[world]++
	var once sync.Once
	return func() { once.Do(func() { l.release(owner, world) }) }, nil
}

func (l *TerminalLimits) release(owner, world string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.inAll--
	if l.owners[owner]--; l.owners[owner] == 0 {
		delete(l.owners, owner)
	}
	if l.worlds[world]--; l.worlds[world] == 0 {
		delete(l.worlds, world)
	}
}
