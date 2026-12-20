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
	// ErrIsolatedBoundaryRefused: an isolated boundary cannot access personal
	// machines, personal worlds, or another isolated boundary.
	ErrIsolatedBoundaryRefused = errors.New("environment: refused by isolated boundary")
	// ErrIsolationRequiresSandbox: an isolated conversation requires a sandbox
	// provider and fails closed when none is configured.
	ErrIsolationRequiresSandbox = errors.New("environment: isolated conversation requires a sandbox")
	// ErrWorldBusy: the world has an active operation fence or blocking holds.
	ErrWorldBusy = errors.New("environment: world is busy")
	// ErrWorldSleeping: the world is currently stopped.
	ErrWorldSleeping = errors.New("environment: world is stopped")
	// ErrWorldReclaimed: the world was permanently reclaimed.
	ErrWorldReclaimed = errors.New("environment: world has been reclaimed")
	// ErrLegacyNoVolumeUpgrade: a legacy world without a persistent volume
	// cannot change spec or be rebuilt destructively.
	ErrLegacyNoVolumeUpgrade = errors.New("environment: legacy world without volume cannot change spec")
	// ErrInvalidBoundary: trust and boundary_id do not form a valid boundary.
	ErrInvalidBoundary = errors.New("environment: invalid boundary")
	// ErrInvalidWorld: a world record violates domain invariants.
	ErrInvalidWorld = errors.New("environment: invalid world")
	// ErrInvalidHold: a hold record violates domain invariants.
	ErrInvalidHold = errors.New("environment: invalid hold")
	// ErrInvalidPreviewPath: initial_path must start with '/', not '//', and
	// contain no control characters or backslashes.
	ErrInvalidPreviewPath = errors.New("environment: invalid preview initial path")
	// ErrInvalidPreviewPort: preview port must be in 1..65535.
	ErrInvalidPreviewPort = errors.New("environment: invalid preview port")
	// ErrInvalidPreview: a preview grant violates domain invariants.
	ErrInvalidPreview = errors.New("environment: invalid preview grant")
	// ErrPreviewRevoked: the preview grant was revoked.
	ErrPreviewRevoked = errors.New("environment: preview revoked")
	// ErrPreviewExpired: the preview grant expired.
	ErrPreviewExpired = errors.New("environment: preview expired")
	// ErrTicketInvalid: the preview exchange ticket is missing, expired, or used.
	ErrTicketInvalid = errors.New("environment: preview ticket invalid")
	// ErrProviderDaemonMismatch: the sandbox provider connected to a different
	// daemon than the one bound in environment_provider_state.
	ErrProviderDaemonMismatch = errors.New("environment: provider daemon mismatch")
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
