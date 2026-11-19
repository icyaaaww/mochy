package domain

import (
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

var (
	// ErrNoFocus: the branch has no execution target and none may be chosen
	// for it.
	ErrNoFocus = errors.New("environment: no focus")
	// ErrMountNotActive: the machine is not mounted on the branch.
	ErrMountNotActive = errors.New("environment: mount not active")
	// ErrMachineRevoked: the machine's pairing was revoked.
	ErrMachineRevoked = errors.New("environment: machine revoked")
	// ErrForeignOwner: the branch or machine belongs to another owner.
	ErrForeignOwner = errors.New("environment: foreign owner")
)

// ErrMachineUnmounted reports that the focused machine was unmounted from
// the branch. The focus is kept, so every later operation says so instead
// of running somewhere else, until the agent switches environment.
type ErrMachineUnmounted struct {
	Machine kernel.MachineID
}

func (e *ErrMachineUnmounted) Error() string {
	return fmt.Sprintf("environment: focused machine %s was unmounted", e.Machine)
}
