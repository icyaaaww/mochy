package domain

import (
	"errors"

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
// deployment has a single local user (the old auth.enabled=false): then
// every world is the caller's. Tree is the asking conversation, empty for
// the user's own requests, which are not confined to one; CrossSession
// says the conversation was granted the owner's others.
type SandboxScope struct {
	Auth         bool
	Owner        kernel.OwnerID
	Tree         kernel.TreeID
	CrossSession bool
}

// CheckSandbox is the old environment.CheckAccess on a world's owner and
// tree labels.
func CheckSandbox(s SandboxScope, owner kernel.OwnerID, tree kernel.TreeID) error {
	switch {
	case !s.Auth:
		return nil
	case owner == "":
		return ErrSandboxNoOwner
	case owner != s.Owner:
		return ErrSandboxForeign
	case !s.CrossSession && s.Tree != "" && tree != "" && tree != s.Tree:
		return ErrSandboxOtherSession
	}
	return nil
}
