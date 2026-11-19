//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"testing"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// askedApprovals records whether anyone asked for the latest approval.
type askedApprovals struct {
	fakeApprovals
	asked int
}

func (a *askedApprovals) LatestApproval(ctx context.Context, o kernel.OwnerID, b kernel.BranchID, subject string) (inboxdomain.ApprovalRef, inboxdomain.ApprovalState, error) {
	a.asked++
	return a.fakeApprovals.LatestApproval(ctx, o, b, subject)
}

// A branch with no focus whose one paired machine is offline fails the
// first operation with ErrMachineOffline and never reads the approval, so
// no card is asked for a machine that could not use the answer; once the
// machine is back the same branch asks for approval as usual.
func TestResolveOfflineOnlyMachineAsksNothing(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	asked := &askedApprovals{fakeApprovals: h.approvals}
	h.resolve.approvals = asked
	h.approve(root, laptop, inboxdomain.ApprovalApproved) // even a granted approval is not applied
	h.status.offline[laptop] = true

	w, err := h.resolve.Do(ctx, root)
	if err != nil {
		t.Fatalf("Resolve = %v; want a world whose operations fail", err)
	}
	var offline *ErrMachineOffline
	if _, err := CallWorld(w).FS().Resolve(ctx, "a.txt"); !errors.As(err, &offline) || offline.Machine != laptop {
		t.Fatalf("operation = %v; want ErrMachineOffline for %s", err, laptop)
	}
	if asked.asked != 0 {
		t.Fatalf("the approval was read %d times for an offline machine", asked.asked)
	}
	if s := h.branches.snap(t, root); len(s.Mounts) != 0 || !s.Focus.None() {
		t.Fatalf("branch changed for an offline machine: %+v", s)
	}

	delete(h.status.offline, laptop)
	if _, err := h.resolve.Do(ctx, root); err != nil {
		t.Fatalf("Resolve once the machine is back = %v; want the granted approval applied", err)
	}
	if asked.asked == 0 {
		t.Fatal("the approval was never read once the machine was online")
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
