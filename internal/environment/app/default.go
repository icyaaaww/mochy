package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// ownerDefault is o's default machine among owned, the owner's machines
// that are not revoked, on a deployment with or without a sandbox
// (domain.DefaultMachine).
func ownerDefault(ctx context.Context, r DefaultsRepo, o kernel.OwnerID, owned []domain.MachineInfo, sandbox bool) (domain.MachineInfo, bool, error) {
	if len(owned) == 0 || (!sandbox && len(owned) == 1) {
		m, ok := domain.DefaultMachine("", false, owned, sandbox)
		return m, ok, nil
	}
	def, set, err := r.Default(ctx, o)
	if err != nil {
		return domain.MachineInfo{}, false, err
	}
	m, ok := domain.DefaultMachine(def, set, owned, sandbox)
	return m, ok, nil
}

// pairedDefault is ownerDefault among o's paired machines: the machine
// use_environment mounts without asking, which UseMachine does and
// ListMachines tells.
func pairedDefault(ctx context.Context, ms Machines, r DefaultsRepo, o kernel.OwnerID, sandbox bool) (domain.MachineInfo, bool, error) {
	owned, err := paired(ctx, ms, o)
	if err != nil {
		return domain.MachineInfo{}, false, err
	}
	return ownerDefault(ctx, r, o, owned, sandbox)
}

// mountDefault mounts p's default machine m on branch b, in place of the
// mounted one, and focuses it, as an approval would but without one: the
// owner chose m, or it is this server's own host or their only machine
// (domain.DefaultMachine). An offline m is *ErrMachineOffline and is not
// mounted.
func mountDefault(ctx context.Context, s MachineStatus, r BranchEnvRepo, p kernel.Principal, b kernel.BranchID, m domain.MachineInfo, at time.Time) error {
	if err := requireOnline(ctx, s, p.Owner, m.Machine); err != nil {
		return err
	}
	return changeBranch(ctx, r, p, b, func(e *domain.BranchEnv) (bool, error) {
		if !e.AllowsAutoDefault(m.Machine) {
			if e.EnvLocked() {
				return false, domain.ErrIsolatedBoundaryRefused
			}
			return false, &domain.ErrMachineUnmounted{Machine: m.Machine}
		}
		return true, e.ApplyApproval(m, at)
	})
}

// DefaultView is an owner's effective default machine and this server's
// own host among their machines; "" is none for either. A picker shows the
// host as a choice of its own, so that working on the host and a choice of
// none are told apart. Sandbox says the deployment runs a sandbox: only
// then is a choice of none somewhere to run.
type DefaultView struct {
	Machine kernel.MachineID
	Host    kernel.MachineID
	Sandbox bool
}

// OwnerDefault reads and updates a caller's default machine.
type OwnerDefault struct {
	defaults DefaultsRepo
	machines Machines
	sandbox  bool
	clock    kernel.Clock
}

func NewOwnerDefault(r Repos, m Machines, sb SandboxPlan, c kernel.Clock) *OwnerDefault {
	return &OwnerDefault{defaults: r.Defaults, machines: m, sandbox: sb.Runs(), clock: c}
}

// Get is the caller's effective default machine (domain.DefaultMachine) and
// this server's own host.
func (u *OwnerDefault) Get(ctx context.Context, p kernel.Principal) (DefaultView, error) {
	owned, err := paired(ctx, u.machines, p.Owner)
	if err != nil {
		return DefaultView{}, err
	}
	m, _, err := ownerDefault(ctx, u.defaults, p.Owner, owned, u.sandbox)
	if err != nil {
		return DefaultView{}, err
	}
	v := DefaultView{Machine: m.Machine, Sandbox: u.sandbox}
	for _, o := range owned {
		if o.Host {
			v.Host = o.Machine
		}
	}
	return v, nil
}

// Set sets the caller's default machine; "" records a choice of none. A
// machine the caller does not own, unknown or revoked included, is
// ErrForeignOwner.
func (u *OwnerDefault) Set(ctx context.Context, p kernel.Principal, m kernel.MachineID) error {
	if m != "" {
		if _, err := ownedMachine(ctx, u.machines, p, m); err != nil {
			return err
		}
	}
	return u.defaults.SetDefault(ctx, p.Owner, m, u.clock.Now())
}
