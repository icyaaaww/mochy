package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
)

// ResolveWorld gives agent mode a branch's world. The returned World is lazy:
// the machine world is ensured only on first use. Each tool call works on
// CallWorld of it, which keeps the machine its first operation resolved, so
// a focus change mid-call cannot move the call's later writes elsewhere; the
// next call sees the change. A focused machine the user unmounted fails each
// operation with *ErrMachineUnmounted.
//
// A branch focused on a sandbox world works there (openSandbox). With no
// focus, a deployment with a sandbox works in the branch's default sandbox
// world, made on its first operation, as the old runner auto-created a
// container; the call that made it reports it (CreatedIn).
//
// With no focus and no sandbox, a branch works on the machine it mounts
// while the owner still holds it, as mounting it by hand was consent, else
// on the owner's default machine (domain.DefaultMachine), mounted without
// asking, as the owner chose it, or it is this server's own host or the
// owner's only machine. Either is focused on the first operation; an
// offline one is ErrMachineOffline and is not focused. Otherwise no focus
// is ErrNoFocus.
type ResolveWorld struct {
	status   MachineStatus
	branches BranchEnvRepo
	defaults DefaultsRepo
	machine  Provisioner
	sandbox  Provisioner // nil without one
	plan     SandboxPlan
	machines Machines
	clock    kernel.Clock
}

func NewResolveWorld(r Repos, w Worlds, sb SandboxPlan, m Machines, s MachineStatus, c kernel.Clock) (*ResolveWorld, error) {
	p, ok := w[MachineProvider]
	if !ok {
		return nil, fmt.Errorf("environment: no %q provisioner in Worlds", MachineProvider)
	}
	u := &ResolveWorld{status: s, branches: r.Branches, defaults: r.Defaults, machine: p, plan: sb, machines: m, clock: c}
	if sb.Provider != "" {
		if u.sandbox, ok = w[sb.Provider]; !ok {
			return nil, fmt.Errorf("environment: no %q provisioner in Worlds", sb.Provider)
		}
	}
	return u, nil
}

// Do is branch b's world for a round, checked without changing anything:
// a branch with nowhere to run is ErrNoFocus. The machine is focused, or
// the default mounted, by the first operation on the world (target), so a
// round whose tools never touch it leaves the branch as it was.
func (u *ResolveWorld) Do(ctx context.Context, b kernel.BranchID) (execenv.World, error) {
	e, _, err := u.branches.Get(ctx, b)
	if err != nil {
		return nil, err
	}
	var unmounted *domain.ErrMachineUnmounted
	if _, err := u.next(ctx, e); err != nil && !errors.As(err, &unmounted) {
		return nil, err
	}
	return &lazyWorld{o: &branchOpener{u: u, branch: b}}, nil
}

// target is where branch b runs now: the machine, or with machine empty
// and a nil error its sandbox world (e's focus, or the default). When
// focusing a machine for an unfocused branch, the write uses the version
// read with no focus so a concurrent explicit focus wins on retry.
func (u *ResolveWorld) target(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, kernel.MachineID, error) {
	var (
		env     *domain.BranchEnv
		machine kernel.MachineID
	)
	err := retryCAS(func() error {
		e, v, err := u.branches.Get(ctx, b)
		if err != nil {
			return err
		}
		n, err := u.next(ctx, e)
		if err != nil {
			return err
		}
		if n.pin != nil {
			if err := requireOnline(ctx, u.status, e.Owner(), n.pin.Machine); err != nil {
				return err
			}
			if err := e.ApplyApproval(*n.pin, u.clock.Now()); err != nil {
				return err
			}
			if _, err := u.branches.Save(ctx, e, v); err != nil {
				return err
			}
		}
		env, machine = e, n.machine
		return nil
	})
	return env, machine, err
}

// pinTarget reads branch b's current target environment without modifying the
// branch or checking machine online status, so pinning before a detachable
// call that never touches the filesystem leaves the branch unchanged. Any
// deferred auto-mount/focus (n.pin != nil) happens on first actual World use.
func (u *ResolveWorld) pinTarget(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, nextOp, error) {
	e, _, err := u.branches.Get(ctx, b)
	if err != nil {
		return nil, nextOp{}, err
	}
	n, err := u.next(ctx, e)
	if err != nil {
		return nil, nextOp{}, err
	}
	return e, n, nil
}

// nextOp is where a branch's next operation runs: a machine, focused or
// still to be focused (pin), or the sandbox.
type nextOp struct {
	machine kernel.MachineID
	pin     *domain.MachineInfo
	sandbox bool
}

// next is where e's next operation runs, read without changing anything:
// its focused machine (with e.Target's error once that was unmounted), the
// deployment's sandbox, the machine e mounts while the owner still holds
// it, else the owner's default machine; none is ErrNoFocus.
func (u *ResolveWorld) next(ctx context.Context, e *domain.BranchEnv) (nextOp, error) {
	switch f := e.Focus(); {
	case f.Machine != "":
		m, err := e.Target()
		return nextOp{machine: m}, err
	case u.sandbox != nil:
		return nextOp{sandbox: true}, nil
	}
	owned, err := paired(ctx, u.machines, e.Owner())
	if err != nil {
		return nextOp{}, err
	}
	for _, m := range owned {
		if e.Mounted(m.Machine) {
			return nextOp{machine: m.Machine, pin: &m}, nil
		}
	}
	def, ok, err := ownerDefault(ctx, u.defaults, e.Owner(), owned, false)
	switch {
	case err != nil:
		return nextOp{}, err
	case !ok:
		return nextOp{}, domain.ErrNoFocus
	}
	return nextOp{machine: def.Machine, pin: &def}, nil
}

// openMachine ensures and opens m's world for owner o. ErrNotFound from
// Ensure means the machine was revoked or changed owner: its mount is
// dropped from branch b and the branch has no focus. ErrOffline is mapped
// through requireOnline so callers get *ErrMachineOffline with the machine's
// name and origin when it is still offline.
func (u *ResolveWorld) openMachine(ctx context.Context, b kernel.BranchID, o kernel.OwnerID, m kernel.MachineID) (execenv.World, error) {
	ref, err := u.machine.Ensure(ctx, MachineKey(m), machineSpec(o))
	if errors.Is(err, execenv.ErrNotFound) {
		if err := u.revoke(ctx, b, m); err != nil {
			return nil, err
		}
		return nil, domain.ErrNoFocus
	}
	if err != nil {
		return nil, u.offlineErr(ctx, o, m, err)
	}
	w, err := u.machine.Open(ctx, ref)
	if err != nil {
		return nil, u.offlineErr(ctx, o, m, err)
	}
	return w, nil
}

func (u *ResolveWorld) offlineErr(ctx context.Context, o kernel.OwnerID, m kernel.MachineID, err error) error {
	if !errors.Is(err, execenv.ErrOffline) {
		return err
	}
	var offline *ErrMachineOffline
	if rerr := requireOnline(ctx, u.status, o, m); errors.As(rerr, &offline) {
		return rerr
	}
	return err
}

func (u *ResolveWorld) revoke(ctx context.Context, b kernel.BranchID, m kernel.MachineID) error {
	return retryCAS(func() error {
		e, v, err := u.branches.Get(ctx, b)
		if err != nil || !e.RevokeMachine(m) {
			return err
		}
		_, err = u.branches.Save(ctx, e, v)
		return err
	})
}
