package app

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

// opener opens the world an operation runs in; opened is the last world it
// opened, nil before the first.
type opener interface {
	open(ctx context.Context) (execenv.World, error)
	opened() execenv.World
}

// branchOpener resolves the branch's focus on every opening. It keeps the
// last opened machine world and reuses it while the focus still names that
// machine. A sandbox world is ensured on every opening, so a world that
// broke since is replaced by the next call.
type branchOpener struct {
	u      *ResolveWorld
	branch kernel.BranchID

	mu      sync.Mutex // serializes Ensure and guards the fields below
	machine kernel.MachineID
	world   execenv.World
}

func (b *branchOpener) open(ctx context.Context) (execenv.World, error) {
	o, err := b.openCreated(ctx)
	return o.world, err
}

// opening is what one opening of a branch's target produced: the world,
// the machine it is ("" for a sandbox world), the WorldKey a sandbox world
// was ensured by ("" for a machine, or a sandbox world not made by key),
// and the sandbox world it made, if any.
type opening struct {
	world   execenv.World
	machine kernel.MachineID
	key     execenv.WorldKey
	created *Created
}

// openCreated is open, with all the opening produced.
func (b *branchOpener) openCreated(ctx context.Context) (opening, error) {
	e, m, err := b.u.target(ctx, b.branch)
	if err != nil {
		return opening{}, err
	}
	return b.openTarget(ctx, e, nextOp{machine: m}, true)
}

// openTarget opens target (e, n). When cache is true (normal foreground open),
// it updates b's cached machine/world and allows sandbox default fallback;
// when cache is false (pinned call), it reuses b.world if b already caches
// n.machine without mutating b's cache, and refuses to silently fall back if
// a pinned sandbox has disappeared. Any deferred auto-mount (n.pin != nil) is
// applied under CAS only if the branch still has no focus.
func (b *branchOpener) openTarget(ctx context.Context, e *domain.BranchEnv, n nextOp, cache bool) (opening, error) {
	if n.pin != nil {
		if err := requireOnline(ctx, b.u.status, e.Owner(), n.pin.Machine); err != nil {
			return opening{}, err
		}
		if err := retryCAS(func() error {
			cur, v, err := b.u.branches.Get(ctx, b.branch)
			if err != nil || !cur.Focus().None() {
				return err
			}
			if err := cur.ApplyApproval(*n.pin, b.u.clock.Now()); err != nil {
				return err
			}
			_, err = b.u.branches.Save(ctx, cur, v)
			return err
		}); err != nil {
			return opening{}, err
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if n.machine == "" {
		o, err := b.u.openSandbox(ctx, e, cache)
		if err != nil {
			return opening{}, err
		}
		if cache {
			b.machine, b.world = "", o.world
		}
		return o, nil
	}
	if b.world != nil && b.machine == n.machine {
		return opening{world: b.world, machine: n.machine}, nil
	}
	opened, err := b.u.openMachine(ctx, b.branch, e.Owner(), n.machine)
	if err != nil {
		return opening{}, err
	}
	if cache {
		b.machine, b.world = n.machine, opened
	}
	return opening{world: opened, machine: n.machine}, nil
}

func (b *branchOpener) opened() execenv.World {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.world
}

// callOpener opens through its branch once and keeps what that opening
// produced; a failed opening is tried again by the next operation.
type callOpener struct {
	b *branchOpener

	mu        sync.Mutex
	op        opening // zero until an opening succeeded
	pinned    bool
	pinnedEnv *domain.BranchEnv
	pinnedOp  nextOp
}

func (c *callOpener) pin(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.op.world != nil || c.pinned {
		return nil
	}
	e, n, err := c.b.u.pinTarget(ctx, c.b.branch)
	if err != nil {
		return err
	}
	c.pinned, c.pinnedEnv, c.pinnedOp = true, e, n
	return nil
}

func (c *callOpener) open(ctx context.Context) (execenv.World, error) {
	o, err := c.opening(ctx)
	return o.world, err
}

// opening is the call's one opening, made by its first operation.
func (c *callOpener) opening(ctx context.Context) (opening, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.op.world != nil {
		return c.op, nil
	}
	var (
		o   opening
		err error
	)
	if c.pinned {
		o, err = c.b.openTarget(ctx, c.pinnedEnv, c.pinnedOp, false)
	} else {
		o, err = c.b.openCreated(ctx)
	}
	if err == nil {
		c.op = o
	}
	return o, err
}

func (c *callOpener) opened() execenv.World {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.op.world
}

// CallWorld is w for one tool call: its first operation resolves the focus
// and every later one stays in that world, as a call's environment was fixed
// when the call began. A world that is not ResolveWorld's is returned as it
// is.
func CallWorld(w execenv.World) execenv.World {
	l, ok := w.(*lazyWorld)
	if !ok {
		return w
	}
	b, ok := l.o.(*branchOpener)
	if !ok {
		return w
	}
	return &lazyWorld{o: &callOpener{b: b}}
}

// PinWorld fixes the target environment of a per-call World before the call
// moves to the background, so a subsequent environment switch in the same
// round cannot redirect the background work. Worlds not created by CallWorld
// pass through with nil.
func PinWorld(ctx context.Context, w execenv.World) error {
	l, ok := w.(*lazyWorld)
	if !ok {
		return nil
	}
	c, ok := l.o.(*callOpener)
	if !ok {
		return nil
	}
	return c.pin(ctx)
}

// lazyWorld is a World whose operations run in the world o opens.
type lazyWorld struct{ o opener }

// Capabilities is the opened world's; before the first operation both
// halves are assumed, and a missing half fails with ErrUnsupported later.
func (w *lazyWorld) Capabilities() execenv.Capabilities {
	if x := w.o.opened(); x != nil {
		return x.Capabilities()
	}
	return execenv.Capabilities{FS: true, Process: true}
}

// Ref is zero until the first operation opened a world.
func (w *lazyWorld) Ref() execenv.Ref {
	if x := w.o.opened(); x != nil {
		return x.Ref()
	}
	return execenv.Ref{}
}

func (w *lazyWorld) FS() execenv.FS           { return lazyFS{w.o} }
func (w *lazyWorld) Process() execenv.Process { return lazyProcess{w.o} }

type lazyFS struct{ o opener }

func (f lazyFS) fs(ctx context.Context) (execenv.FS, error) {
	x, err := f.o.open(ctx)
	if err != nil {
		return nil, err
	}
	return x.FS(), nil
}

func (f lazyFS) Resolve(ctx context.Context, path string) (execenv.Target, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return execenv.Target{}, err
	}
	return x.Resolve(ctx, path)
}

func (f lazyFS) Stat(ctx context.Context, t execenv.Target) (execenv.Info, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return execenv.Info{}, err
	}
	return x.Stat(ctx, t)
}

func (f lazyFS) Read(ctx context.Context, t execenv.Target, off, max int64) ([]byte, execenv.Version, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return nil, "", err
	}
	return x.Read(ctx, t, off, max)
}

func (f lazyFS) Write(ctx context.Context, t execenv.Target, data []byte, g execenv.Guard) (execenv.Version, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return "", err
	}
	return x.Write(ctx, t, data, g)
}

func (f lazyFS) Remove(ctx context.Context, t execenv.Target, g execenv.Guard) error {
	x, err := f.fs(ctx)
	if err != nil {
		return err
	}
	return x.Remove(ctx, t, g)
}

func (f lazyFS) ReadDir(ctx context.Context, t execenv.Target) ([]execenv.Info, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return nil, err
	}
	return x.ReadDir(ctx, t)
}

var _ execenv.Trees = lazyFS{}

// trees is the opened world's Trees; a world without one is ErrUnsupported.
func (f lazyFS) trees(ctx context.Context) (execenv.Trees, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return nil, err
	}
	t, ok := x.(execenv.Trees)
	if !ok {
		return nil, fmt.Errorf("%w: the world moves files one at a time", execenv.ErrUnsupported)
	}
	return t, nil
}

func (f lazyFS) Archive(ctx context.Context, t execenv.Target) (io.ReadCloser, error) {
	x, err := f.trees(ctx)
	if err != nil {
		return nil, err
	}
	return x.Archive(ctx, t)
}

func (f lazyFS) Extract(ctx context.Context, t execenv.Target, r io.Reader) error {
	x, err := f.trees(ctx)
	if err != nil {
		return err
	}
	return x.Extract(ctx, t, r)
}

func (f lazyFS) Walk(ctx context.Context, t execenv.Target) ([]execenv.TreeFile, error) {
	x, err := f.trees(ctx)
	if err != nil {
		return nil, err
	}
	return x.Walk(ctx, t)
}

// Grep is the opened world's search; a world whose FS has none returns
// ErrUnsupported.
func (f lazyFS) Grep(ctx context.Context, q execenv.GrepQuery) (execenv.GrepResult, error) {
	x, err := f.fs(ctx)
	if err != nil {
		return execenv.GrepResult{}, err
	}
	s, ok := x.(execenv.Searcher)
	if !ok {
		return execenv.GrepResult{}, execenv.ErrUnsupported
	}
	return s.Grep(ctx, q)
}

type lazyProcess struct{ o opener }

func (p lazyProcess) proc(ctx context.Context) (execenv.Process, error) {
	x, err := p.o.open(ctx)
	if err != nil {
		return nil, err
	}
	return x.Process(), nil
}

func (p lazyProcess) Start(ctx context.Context, key execenv.StartKey, c execenv.Cmd) error {
	x, err := p.proc(ctx)
	if err != nil {
		return err
	}
	return x.Start(ctx, key, c)
}

func (p lazyProcess) Read(ctx context.Context, key execenv.StartKey, off int64, max int) (execenv.Chunk, error) {
	x, err := p.proc(ctx)
	if err != nil {
		return execenv.Chunk{}, err
	}
	return x.Read(ctx, key, off, max)
}

func (p lazyProcess) Wait(ctx context.Context, key execenv.StartKey) (execenv.Exit, error) {
	x, err := p.proc(ctx)
	if err != nil {
		return execenv.Exit{}, err
	}
	return x.Wait(ctx, key)
}

func (p lazyProcess) Kill(ctx context.Context, key execenv.StartKey, grace time.Duration) error {
	x, err := p.proc(ctx)
	if err != nil {
		return err
	}
	return x.Kill(ctx, key, grace)
}

func (p lazyProcess) Release(ctx context.Context, key execenv.StartKey) error {
	x, err := p.proc(ctx)
	if err != nil {
		return err
	}
	return x.Release(ctx, key)
}

func (p lazyProcess) Write(ctx context.Context, key execenv.StartKey, data []byte) error {
	x, err := p.proc(ctx)
	if err != nil {
		return err
	}
	return x.Write(ctx, key, data)
}

func (p lazyProcess) Interrupt(ctx context.Context, key execenv.StartKey) error {
	x, err := p.proc(ctx)
	if err != nil {
		return err
	}
	return x.Interrupt(ctx, key)
}
