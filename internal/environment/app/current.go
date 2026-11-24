package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// CurrentKind is what a branch's next operation runs on.
type CurrentKind string

const (
	CurrentMachine CurrentKind = "machine"
	CurrentSandbox CurrentKind = "sandbox"
)

// Current is where a branch's next operation runs. Kind is "" when there
// is nowhere yet: no focus, no sandbox, no held machine mounted and no
// default machine, or a focused machine since unmounted. ID is the
// machine, or the sandbox world's short ID; it is "" for a sandbox world
// its first operation makes.
type Current struct {
	Kind CurrentKind
	ID   string
}

// Current is where caller p's branch b runs its next operation, read
// without changing anything (next).
func (u *ResolveWorld) Current(ctx context.Context, p kernel.Principal, b kernel.BranchID) (Current, error) {
	e, _, err := ownBranch(ctx, u.branches, p, b)
	if err != nil {
		return Current{}, err
	}
	n, err := u.next(ctx, e)
	var unmounted *domain.ErrMachineUnmounted
	switch {
	case errors.Is(err, domain.ErrNoFocus), errors.As(err, &unmounted):
		return Current{}, nil
	case err != nil:
		return Current{}, err
	case n.sandbox:
		return Current{Kind: CurrentSandbox, ID: ShortID(e.Focus().Sandbox.Handle)}, nil
	}
	return Current{Kind: CurrentMachine, ID: string(n.machine)}, nil
}
