// Package domain holds the environment rules: each branch's focus and its
// approved machine mounts. Approval state is never stored here; it is owned
// by inbox and only read through the app layer.
package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Focus is the branch's execution target: a machine or a sandbox, at most
// one of them. The zero Focus is None.
type Focus struct {
	Machine kernel.MachineID
	Sandbox SandboxFocus
}

// SandboxFocus names a world of the deployment's sandbox provider. Key is
// the provider's WorldKey, which ensures (and so heals) it; it is empty
// for a world the provider did not make by key, which is only opened.
// Handle is the incarnation the branch last used: a different one after
// ensuring means the world was made anew.
type SandboxFocus struct {
	Key    string
	Handle string
}

// None reports whether the branch has no focus.
func (f Focus) None() bool { return f.Machine == "" && f.Sandbox == SandboxFocus{} }

// OnSandbox reports whether the focus is a sandbox.
func (f Focus) OnSandbox() bool { return f.Sandbox != SandboxFocus{} }

// Mount is an approved machine mount. Only approved mounts exist.
type Mount struct {
	Machine    kernel.MachineID
	AttachedAt time.Time
}

// MachineInfo is what a use case reads from machine before mounting.
type MachineInfo struct {
	Machine kernel.MachineID
	Owner   kernel.OwnerID
	Revoked bool
}

// ApprovalSubject names one mount approval; it matches the key of
// Approvals.Latest field by field.
type ApprovalSubject struct {
	Owner   kernel.OwnerID
	Branch  kernel.BranchID
	Machine kernel.MachineID
}

// ApprovalRef identifies the approval question by the tool call that asked it.
type ApprovalRef struct {
	Run        kernel.RunID
	ToolCallID string
}
