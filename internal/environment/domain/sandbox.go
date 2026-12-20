package domain

import (
	"errors"
	"slices"

	"github.com/mochyai/mochy/internal/kernel"
)

var (
	// ErrSandboxNoOwner: auth is on and the sandbox world carries no owner,
	// so it is nobody's to use; it reads as not found.
	ErrSandboxNoOwner = errors.New("environment has no owner label")
	// ErrSandboxForeign: the sandbox world belongs to another owner.
	ErrSandboxForeign = errors.New("environment belongs to another user")
	// ErrSandboxOtherSession: the sandbox world belongs to another
	// conversation of the same owner, and this one was not granted the
	// owner's other conversations.
	ErrSandboxOtherSession = errors.New("environment belongs to another session")
)

// SandboxScope is who asks for a sandbox world. Auth is false where the
// deployment has a single local user: owner/tree checks are skipped then,
// while Boundary confinement still runs unconditionally. Tree is the asking
// conversation, empty for the user's own requests, which are not confined to
// one; CrossSession says the conversation was granted the owner's others.
type SandboxScope struct {
	Auth          bool
	Owner         kernel.OwnerID
	Tree          kernel.TreeID
	CrossSession  bool
	Boundary      Boundary
	MountedWorlds []string
}

// CheckBoundaryAccess enforces trust boundary isolation for a caller accessing
// a target resource. An isolated caller may access only resources with the
// exact same non-empty isolated boundary ID; unknown non-personal trusts fail
// closed.
func CheckBoundaryAccess(caller, target Boundary) error {
	if caller.Trust == "" || caller.Trust == TrustPersonal {
		return nil
	}
	if caller.Trust != TrustIsolated || caller.ID == "" {
		return ErrIsolatedBoundaryRefused
	}
	if target.Trust != TrustIsolated || target.ID != caller.ID {
		return ErrIsolatedBoundaryRefused
	}
	return nil
}

// CheckSandbox checks a caller's SandboxScope against a personal world's owner
// and tree labels. Boundary checks run before checking s.Auth.
func CheckSandbox(s SandboxScope, owner kernel.OwnerID, tree kernel.TreeID) error {
	return CheckSandboxBoundary(s, owner, tree, Boundary{})
}

// CheckSandboxBoundary enforces boundary confinement (before s.Auth!) followed
// by owner and session checks when s.Auth is true.
func CheckSandboxBoundary(s SandboxScope, owner kernel.OwnerID, tree kernel.TreeID, target Boundary) error {
	if err := CheckBoundaryAccess(s.Boundary, target); err != nil {
		return err
	}
	switch {
	case !s.Auth:
		return nil
	case owner == "":
		return ErrSandboxNoOwner
	case owner != s.Owner:
		return ErrSandboxForeign
	case !s.Boundary.IsIsolated() && !s.CrossSession && s.Tree != "" && tree != "" && tree != s.Tree:
		return ErrSandboxOtherSession
	}
	return nil
}

// CheckSandboxWorld checks a caller's SandboxScope against w and an optional
// legacy session tree label. Locked/isolated branches may access any world
// explicitly mounted in s.MountedWorlds regardless of the world's creation-time
// trust while still enforcing owner checks when s.Auth is true.
func CheckSandboxWorld(s SandboxScope, w World, tree kernel.TreeID) error {
	if s.Boundary.IsIsolated() && w.ID != "" && slices.Contains(s.MountedWorlds, w.ID) {
		switch {
		case !s.Auth:
			return nil
		case w.Owner == "":
			return ErrSandboxNoOwner
		case w.Owner != s.Owner:
			return ErrSandboxForeign
		default:
			return nil
		}
	}
	return CheckSandboxBoundary(s, w.Owner, tree, w.Boundary())
}
