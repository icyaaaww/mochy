//go:build darwin || linux

// Package fake is an execenv provider for tests only. World state and
// process records live in a Backend in memory; files and processes are real,
// under a host directory, so the contract's process semantics (argv, process
// groups, signals, a PTY) are exercised as they are. It isolates nothing and
// must never back a production world.
package fake

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

// ProviderID is the Ref.Provider of every fake world.
const ProviderID = "fake"

// ErrCrashed is returned by a Crashing instance's Start after the process
// was claimed and started, as if the caller died before learning the result.
var ErrCrashed = errors.New("fake: crashed after start")

// Backend is the shared state behind any number of Provisioner instances,
// standing in for what a real provider keeps in its daemon or containers.
type Backend struct {
	base string

	mu       sync.Mutex
	readWait chan struct{} // observer of the next blocked Process.Read
	changed  chan struct{} // closed and replaced on every state change
	seq      int
	worlds   map[string]*world // by handle, destroyed ones included
	live     map[execenv.WorldKey]*world
	keyOwner map[execenv.WorldKey]kernel.OwnerID
}

type world struct {
	handle    string
	key       execenv.WorldKey
	label     execenv.Label
	root      string
	rootOwned bool
	destroyed bool
	down      bool
	procs     map[execenv.StartKey]*proc
	terms     map[*terminal]struct{}
}

// NewBackend returns an empty backend whose owned roots are created under
// base, a directory the caller removes.
func NewBackend(base string) *Backend {
	return &Backend{
		base:     base,
		changed:  make(chan struct{}),
		worlds:   map[string]*world{},
		live:     map[execenv.WorldKey]*world{},
		keyOwner: map[execenv.WorldKey]kernel.OwnerID{},
	}
}

// Provisioner is one instance on a Backend; instances share all state.
type Provisioner struct {
	b     *Backend
	crash bool
}

var _ execenv.Provisioner = (*Provisioner)(nil)

// New returns a fresh instance on b.
func (b *Backend) New() *Provisioner { return &Provisioner{b: b} }

// Crashing returns an instance whose Process.Start returns ErrCrashed after
// it claimed the key and started the process.
func (b *Backend) Crashing() *Provisioner { return &Provisioner{b: b, crash: true} }

// broadcast wakes every long poll; b.mu must be held.
func (b *Backend) broadcast() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// lookup returns the world of ref; b.mu must be held.
func (b *Backend) lookup(ref execenv.Ref) (*world, error) {
	w, ok := b.worlds[ref.Handle]
	if ref.Provider != ProviderID || !ok || w.destroyed {
		return nil, execenv.ErrNotFound
	}
	if w.down {
		return nil, execenv.ErrUnavailable
	}
	return w, nil
}

func (w *world) ref() execenv.Ref { return execenv.Ref{Provider: ProviderID, Handle: w.handle} }

// Ensure binds key to the first owner that ensures it; any other owner gets
// ErrNotFound, like a machine paired to someone else. An empty spec.Root
// gives a provider-created root; a set one is used as is (RootOwned=false).
func (p *Provisioner) Ensure(ctx context.Context, key execenv.WorldKey, spec execenv.Spec) (execenv.Ref, error) {
	switch {
	case key == "":
		return execenv.Ref{}, fmt.Errorf("fake: ensure needs a key")
	case spec.Owner == "":
		// An unauthenticated caller owns nothing: fail closed.
		return execenv.Ref{}, fmt.Errorf("%w: no owner", execenv.ErrNotFound)
	}
	b := p.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if o, ok := b.keyOwner[key]; ok && o != spec.Owner {
		return execenv.Ref{}, execenv.ErrNotFound
	}
	if w, ok := b.live[key]; ok {
		if w.down {
			return execenv.Ref{}, execenv.ErrUnavailable
		}
		return w.ref(), nil
	}
	b.seq++
	w := &world{
		handle: string(key) + "#" + strconv.Itoa(b.seq),
		key:    key, label: spec.Label, root: spec.Root,
		procs: map[execenv.StartKey]*proc{},
		terms: map[*terminal]struct{}{},
	}
	if w.root == "" {
		w.root = filepath.Join(b.base, "w"+strconv.Itoa(b.seq))
		w.rootOwned = true
	}
	if err := os.MkdirAll(w.root, 0o755); err != nil {
		return execenv.Ref{}, fmt.Errorf("fake: create root: %w", err)
	}
	real, err := filepath.EvalSymlinks(w.root) // resolve compares real paths
	if err != nil {
		return execenv.Ref{}, fmt.Errorf("fake: root: %w", err)
	}
	w.root = real
	b.keyOwner[key] = spec.Owner
	b.worlds[w.handle] = w
	b.live[key] = w
	return w.ref(), nil
}

func (p *Provisioner) Inspect(ctx context.Context, ref execenv.Ref) (execenv.Status, error) {
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	w, err := p.b.lookup(ref)
	if err != nil {
		return execenv.Status{}, err
	}
	return execenv.Status{Alive: true, RootOwned: w.rootOwned}, nil
}

func (p *Provisioner) List(ctx context.Context, label execenv.Label) ([]execenv.Ref, error) {
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	var refs []execenv.Ref
	for _, w := range p.b.live {
		if w.label == label {
			refs = append(refs, w.ref())
		}
	}
	slices.SortFunc(refs, func(a, b execenv.Ref) int { return strings.Compare(a.Handle, b.Handle) })
	return refs, nil
}

func (p *Provisioner) Open(ctx context.Context, ref execenv.Ref) (execenv.World, error) {
	p.b.mu.Lock()
	defer p.b.mu.Unlock()
	w, ok := p.b.worlds[ref.Handle]
	if ref.Provider != ProviderID || !ok || w.destroyed {
		return nil, execenv.ErrNotFound
	}
	return &view{p: p, ref: ref}, nil
}
