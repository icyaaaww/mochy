//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// A branch with no focus whose one paired machine is offline fails the
// first operation with ErrMachineOffline and is not mounted; once the
// machine is back the same branch mounts and focuses it.
func TestResolveOfflineOnlyMachineMountsWhenOnline(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.status.offline[laptop] = true

	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatalf("Resolve = %v; want a world whose operations fail", err)
	}
	var offline *ErrMachineOffline
	if _, err := CallWorld(w).FS().Resolve(ctx, "a.txt"); !errors.As(err, &offline) || offline.Machine != laptop {
		t.Fatalf("operation = %v; want ErrMachineOffline for %s", err, laptop)
	}
	if s := h.branches.snap(t, root); len(s.Mounts) != 0 || !s.Focus.None() {
		t.Fatalf("branch changed for an offline machine: %+v", s)
	}

	delete(h.status.offline, laptop)
	if _, err := h.resolve.Do(ctx, root); err != nil {
		t.Fatalf("Resolve once the machine is back = %v; want the machine mounted", err)
	}
	if !focusedOn(t, h, root, laptop) {
		t.Fatalf("branch %+v; want %s mounted and focused", h.branches.snap(t, root), laptop)
	}
}

// failingBranches is a branch store that is down.
type failingBranches struct {
	BranchEnvRepo
	err error
}

func (f failingBranches) Get(context.Context, kernel.BranchID) (*domain.BranchEnv, int64, error) {
	return nil, 0, f.err
}

// A store failure while reading the branch comes back as itself: it is
// neither "no focus" (which would tell the model to pick a machine) nor a
// world.
func TestResolveStoreErrorPassesThrough(t *testing.T) {
	h := newHarness(t)
	down := errors.New("db down")
	h.resolve.branches = failingBranches{h.branches, down}
	w, err := h.resolve.Do(context.Background(), root)
	if !errors.Is(err, down) || errors.Is(err, domain.ErrNoFocus) || w != nil {
		t.Fatalf("Resolve = %v, %v; want the store's error and no world", w, err)
	}
}
