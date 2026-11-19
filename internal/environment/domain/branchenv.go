package domain

import (
	"slices"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// BranchEnv is one branch's focus and approved mount. Owner and Tree are
// fixed at creation. A branch mounts at most one machine; the focus may name
// a machine the user unmounted since.
type BranchEnv struct {
	branch kernel.BranchID
	owner  kernel.OwnerID
	tree   kernel.TreeID
	focus  Focus
	mounts []Mount
}

// BranchEnvSnapshot is the persisted form of a BranchEnv.
type BranchEnvSnapshot struct {
	Branch kernel.BranchID
	Owner  kernel.OwnerID
	Tree   kernel.TreeID
	Focus  Focus
	Mounts []Mount
}

// NewBranchEnv starts the root branch of a new tree: no focus, no mounts.
func NewBranchEnv(b kernel.BranchID, o kernel.OwnerID, t kernel.TreeID) *BranchEnv {
	return &BranchEnv{branch: b, owner: o, tree: t}
}

// Inherit starts child with parent's owner, tree, focus and every mount.
func Inherit(parent *BranchEnv, child kernel.BranchID) *BranchEnv {
	return &BranchEnv{
		branch: child, owner: parent.owner, tree: parent.tree,
		focus: parent.focus, mounts: slices.Clone(parent.mounts),
	}
}

// RestoreBranchEnv rebuilds a BranchEnv from its snapshot.
func RestoreBranchEnv(s BranchEnvSnapshot) *BranchEnv {
	return &BranchEnv{
		branch: s.Branch, owner: s.Owner, tree: s.Tree,
		focus: s.Focus, mounts: slices.Clone(s.Mounts),
	}
}

func (e *BranchEnv) Snapshot() BranchEnvSnapshot {
	return BranchEnvSnapshot{
		Branch: e.branch, Owner: e.owner, Tree: e.tree,
		Focus: e.focus, Mounts: slices.Clone(e.mounts),
	}
}

func (e *BranchEnv) Branch() kernel.BranchID { return e.branch }
func (e *BranchEnv) Owner() kernel.OwnerID   { return e.owner }
func (e *BranchEnv) Tree() kernel.TreeID     { return e.tree }
func (e *BranchEnv) Focus() Focus            { return e.focus }
func (e *BranchEnv) Mounts() []Mount         { return slices.Clone(e.mounts) }

// Mounted reports whether m is mounted on the branch.
func (e *BranchEnv) Mounted(m kernel.MachineID) bool { return e.index(m) >= 0 }

func (e *BranchEnv) index(m kernel.MachineID) int {
	return slices.IndexFunc(e.mounts, func(x Mount) bool { return x.Machine == m })
}

// AttachApproved mounts an approved machine. A branch mounts one machine at
// a time, so another mounted machine is replaced; the focus is not moved,
// and a focus on the replaced machine stays to say it was unmounted. It
// reports whether anything changed; mounting the mounted machine is a no-op.
func (e *BranchEnv) AttachApproved(m MachineInfo, at time.Time) (bool, error) {
	switch {
	case m.Owner != e.owner:
		return false, ErrForeignOwner
	case m.Revoked:
		return false, ErrMachineRevoked
	case e.Mounted(m.Machine) && len(e.mounts) == 1:
		return false, nil
	}
	e.mounts = []Mount{{Machine: m.Machine, AttachedAt: at}}
	return true, nil
}

// ApplyApproval applies an agent-path approval: it mounts the machine,
// replacing the mounted one, and focuses it, since the agent asked for it to
// work there.
func (e *BranchEnv) ApplyApproval(m MachineInfo, at time.Time) error {
	if _, err := e.AttachApproved(m, at); err != nil {
		return err
	}
	e.focus = Focus{Machine: m.Machine}
	return nil
}

// Detach unmounts m. A focus on it is kept, so the next operation reports
// the machine unmounted instead of running somewhere else.
func (e *BranchEnv) Detach(m kernel.MachineID) error {
	if !e.Mounted(m) {
		return ErrMountNotActive
	}
	i := e.index(m)
	e.mounts = slices.Delete(e.mounts, i, i+1)
	return nil
}

// RevokeMachine drops m after its pairing was revoked; a focus on it
// becomes None. It reports whether anything changed.
func (e *BranchEnv) RevokeMachine(m kernel.MachineID) bool {
	if !e.Mounted(m) {
		return false
	}
	i := e.index(m)
	e.mounts = slices.Delete(e.mounts, i, i+1)
	if e.focus.Machine == m {
		e.focus = Focus{}
	}
	return true
}

// FocusMachine focuses a mounted machine.
func (e *BranchEnv) FocusMachine(m kernel.MachineID) error {
	if !e.Mounted(m) {
		return ErrMountNotActive
	}
	e.focus = Focus{Machine: m}
	return nil
}

func (e *BranchEnv) ClearFocus() { e.focus = Focus{} }

// FocusSandbox focuses a sandbox world; mounts are unchanged, so a mounted
// machine stays mounted for a later switch back.
func (e *BranchEnv) FocusSandbox(f SandboxFocus) { e.focus = Focus{Sandbox: f} }

// Target resolves the focus to the machine to run on. A focused machine
// that is no longer mounted is *ErrMachineUnmounted; a sandbox focus or
// none is ErrNoFocus.
func (e *BranchEnv) Target() (kernel.MachineID, error) {
	switch {
	case e.focus.Machine == "":
		return "", ErrNoFocus
	case !e.Mounted(e.focus.Machine):
		return "", &ErrMachineUnmounted{Machine: e.focus.Machine}
	}
	return e.focus.Machine, nil
}
