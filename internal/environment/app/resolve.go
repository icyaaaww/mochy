package app

import (
	"context"
	"errors"
	"fmt"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"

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
// With no focus and no sandbox, a branch whose owner has exactly one paired
// machine needs that machine's mount approval, asked with the same card
// use_environment asks with: an approval already granted is applied on the
// spot, anything else is ErrAwaitingApproval; an offline machine is
// ErrMachineOffline and nothing is asked. A machine is never chosen without
// one. Otherwise no focus is ErrNoFocus.
type ResolveWorld struct {
	status    MachineStatus
	branches  BranchEnvRepo
	machine   Provisioner
	sandbox   Provisioner // nil without one
	plan      SandboxPlan
	machines  Machines
	approvals Approvals
	apply     *ApplyMountApproval
}

func NewResolveWorld(r Repos, w Worlds, sb SandboxPlan, m Machines, s MachineStatus, a Approvals, apply *ApplyMountApproval) (*ResolveWorld, error) {
	p, ok := w[MachineProvider]
	if !ok {
		return nil, fmt.Errorf("environment: no %q provisioner in Worlds", MachineProvider)
	}
	u := &ResolveWorld{status: s, branches: r.Branches, machine: p, plan: sb, machines: m, approvals: a, apply: apply}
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
// and a nil error its sandbox world (e's focus, or the default).
func (u *ResolveWorld) target(ctx context.Context, b kernel.BranchID) (*domain.BranchEnv, kernel.MachineID, error) {
	e, _, err := u.branches.Get(ctx, b)
	if err != nil {
		return nil, "", err
	}
	f := e.Focus()
	switch {
	case f.Machine != "":
		m, err := e.Target()
		return e, m, err
	case u.sandbox != nil:
		return e, "", nil
	}
	m, err := u.defaultMachine(ctx, e)
	return e, m, err
}

// defaultMachine handles a branch without focus.
func (u *ResolveWorld) defaultMachine(ctx context.Context, e *domain.BranchEnv) (kernel.MachineID, error) {
	paired, err := paired(ctx, u.machines, e.Owner())
	if err != nil {
		return "", err
	}
	if len(paired) != 1 {
		return "", domain.ErrNoFocus
	}
	s := domain.ApprovalSubject{Owner: e.Owner(), Branch: e.Branch(), Machine: paired[0].Machine}
	st, err := ownedStatus(ctx, u.status, s.Owner, s.Machine)
	if err != nil {
		return "", err
	}
	view := MachineView{Status: st}
	if !view.Online() {
		return "", &ErrMachineOffline{Machine: s.Machine, Name: view.Label()}
	}
	latest, state, err := u.approvals.LatestApproval(ctx, s.Owner, s.Branch, string(s.Machine))
	if err != nil {
		return "", err
	}
	await := &ErrAwaitingApproval{Subject: s, Ask: approvalIntent(ctx, u.status, s.Owner, e, view)}
	if state.Status != inboxdomain.ApprovalApproved {
		return "", await
	}
	if err := u.apply.Do(ctx, MountSettle{Ref: domain.ApprovalRef{Run: latest.Run, ToolCallID: latest.ToolCallID}, Owner: s.Owner, Branch: s.Branch, Machine: s.Machine}); err != nil {
		return "", err
	}
	// A focus cleared after an earlier application stays cleared until a
	// new approval is applied.
	e, _, err = u.branches.Get(ctx, s.Branch)
	if err != nil {
		return "", err
	}
	if m, err := e.Target(); err == nil {
		return m, nil
	}
	return "", await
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
