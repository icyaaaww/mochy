package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/environment/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// ApplyMountApproval applies an approved mount (use_environment's resumed
// call and the read repair in ResolveWorld): it mounts the machine, in
// place of the mounted one, and focuses it. The machine is checked again
// first, as either may have changed while the user decided: one that went
// offline is *ErrMachineOffline and is not mounted. An approval applied
// before returns nil.
type ApplyMountApproval struct {
	status   MachineStatus
	machines Machines
	tx       Transactor
	bind     Binder
	clock    kernel.Clock
}

func NewApplyMountApproval(s MachineStatus, m Machines, t Transactor, b Binder, c kernel.Clock) *ApplyMountApproval {
	return &ApplyMountApproval{status: s, machines: m, tx: t, bind: b, clock: c}
}

func (u *ApplyMountApproval) Do(ctx context.Context, s MountSettle) error {
	info, err := machineInfo(ctx, u.machines, s.Machine)
	if err != nil {
		return err
	}
	if info.Owner == s.Owner && !info.Revoked {
		st, err := ownedStatus(ctx, u.status, s.Owner, s.Machine)
		if err != nil {
			return err
		}
		if v := (MachineView{Status: st}); !v.Online() {
			return &ErrMachineOffline{Machine: s.Machine, Name: v.Label()}
		}
	}
	err = retryCAS(func() error {
		return u.tx.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			r := u.bind(tx)
			e, v, err := r.Branches.Get(ctx, s.Branch)
			if err != nil {
				return err
			}
			if e.Owner() != s.Owner {
				return domain.ErrForeignOwner
			}
			if err := e.ApplyApproval(info, u.clock.Now()); err != nil {
				return err
			}
			_, err = r.Branches.ApplyApproval(ctx, e, v, s.Ref)
			return err
		})
	})
	if errors.Is(err, ErrAlreadyApplied) {
		return nil
	}
	return err
}
