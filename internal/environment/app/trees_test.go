//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/execenv/fake"
	"github.com/mochyai/mochy/internal/kernel"
)

// treesProvisioner opens worlds whose FS moves trees.
type treesProvisioner struct{ *inventory }

func (p treesProvisioner) Open(ctx context.Context, ref execenv.Ref) (execenv.World, error) {
	w, err := p.inventory.Open(ctx, ref)
	if err != nil {
		return nil, err
	}
	return treesWorld{w}, nil
}

type treesWorld struct{ execenv.World }

func (w treesWorld) FS() execenv.FS { return treesFS{w.World.FS()} }

type treesFS struct{ execenv.FS }

func (treesFS) Archive(context.Context, execenv.Target) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("tar")), nil
}
func (treesFS) Extract(context.Context, execenv.Target, io.Reader) error { return nil }
func (treesFS) Walk(context.Context, execenv.Target) ([]execenv.TreeFile, error) {
	return []execenv.TreeFile{{Rel: "a", Size: 1}}, nil
}

// A call's world moves trees when the world it opens does, and answers
// ErrUnsupported when that world moves files one at a time.
func TestCallWorldTrees(t *testing.T) {
	ctx := context.Background()
	for _, moves := range []bool{true, false} {
		h := newSandboxHarness(t, true)
		if moves {
			w := Worlds{MachineProvider: h.worlds, fake.ProviderID: treesProvisioner{h.inv}}
			var err error
			if h.resolve, err = NewResolveWorld(Repos{Branches: h.branches, Trees: &memTrees{granted: map[kernel.TreeID]bool{}}, Defaults: h.defaults},
				w, h.resolve.plan, h.machines, h.status, h.clock); err != nil {
				t.Fatal(err)
			}
		}
		w, err := h.resolve.Do(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		tr, ok := CallWorld(w).FS().(execenv.Trees)
		if !ok {
			t.Fatal("a call's FS does not forward Trees")
		}
		files, err := tr.Walk(ctx, execenv.Target{Path: "/w"})
		if moves && (err != nil || len(files) != 1) {
			t.Fatalf("Walk through a world that moves trees = %v, %v", files, err)
		}
		if !moves && !errors.Is(err, execenv.ErrUnsupported) {
			t.Fatalf("Walk through a world that does not = %v, want ErrUnsupported", err)
		}
	}
}
