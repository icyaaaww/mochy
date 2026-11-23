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
// With no focus and no sandbox, a branch works on the owner's default
// machine (domain.DefaultMachine): it is mounted and focused without
// asking, as the owner chose it, or it is this server's own host or the
// owner's only machine. An offline default is ErrMachineOffline and is not
// mounted. Otherwise no focus is ErrNoFocus.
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

func (u *ResolveWorld) Do(ctx context.Context, b kernel.BranchID) (execenv.World, error) {
	var (
		unmounted *domain.ErrMachineUnmounted
		offline   *ErrMachineOffline
	)
	if _, _, err := u.target(ctx, b); err != nil && !errors.As(err, &unmounted) && !errors.As(err, &offline) {
		return nil, err
	}
	return &lazyWorld{o: &branchOpener{u: u, branch: b}}, nil
}

// target is where branch b runs now: the machine, or with machine empty
// and a nil error its sandbox world (e's focus, or the default). When
// mounting the owner's default for an unfocused branch, the write uses the
// version read with no focus so a concurrent explicit focus wins on retry.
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
		if n.def != nil {
			if err := requireOnline(ctx, u.status, e.Owner(), n.def.Machine); err != nil {
				return err
			}
			if err := e.ApplyApproval(*n.def, u.clock.Now()); err != nil {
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

// nextOp is where a branch's next operation runs: a machine, focused or
// the owner's default still to be mounted (def), or the sandbox.
type nextOp struct {
	machine kernel.MachineID
	def     *domain.MachineInfo
	sandbox bool
}

// next is where e's next operation runs, read without changing anything:
// its focused machine (with e.Target's error once that was unmounted), the
// deployment's sandbox, else the owner's default machine; none is
// ErrNoFocus.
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
	def, ok, err := ownerDefault(ctx, u.defaults, e.Owner(), owned, false)
	switch {
	case err != nil:
		return nextOp{}, err
	case !ok:
		return nextOp{}, domain.ErrNoFocus
	}
	return nextOp{machine: def.Machine, def: &def}, nil
}

// openMachine ensures and opens m's world for owner o. ErrNotFound from
// Ensure means the machine was revoked or changed owner: its mount is
// dropped from branch b and the branch has no focus.
func (u *ResolveWorld) openMachine(ctx context.Context, b kernel.BranchID, o kernel.OwnerID, m kernel.MachineID) (execenv.World, error) {
	ref, err := u.machine.Ensure(ctx, MachineKey(m), machineSpec(o))
	if errors.Is(err, execenv.ErrNotFound) {
		if err := u.revoke(ctx, b, m); err != nil {
			return nil, err
		}
		return nil, domain.ErrNoFocus
	}
	if err != nil {
		return nil, err
	}
	return u.machine.Open(ctx, ref)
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
