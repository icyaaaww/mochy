package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
)

// RegisterLocal registers the desktop's own host as a machine of owner. It
// is an idempotent upsert: the same (owner, install) yields the same ID.
func (s *Service) RegisterLocal(ctx context.Context, owner kernel.OwnerID, install domain.InstallID, meta domain.Metadata) (kernel.MachineID, error) {
	if _, err := kernel.ParseID[kernel.OwnerID](string(owner)); err != nil {
		return "", domain.ErrNotOwner
	}
	if _, err := kernel.ParseID[domain.InstallID](string(install)); err != nil {
		return "", errors.Join(domain.ErrInvalid, err)
	}
	m := domain.NewLocalMachine(owner, install, meta)
	err := s.do(ctx, func(tx Tx) error {
		if _, _, err := tx.GetMachine(ctx, m.ID()); !errors.Is(err, ErrNotFound) {
			return err
		}
		return tx.CreateMachine(m)
	})
	if errors.Is(err, ErrConflict) {
		err = nil // a concurrent register created it
	}
	if err != nil {
		return "", err
	}
	return m.ID(), nil
}

// Machine reads machine id outside a Tx; an unknown id is an error
// matching ErrNotFound and store.ErrNotFound.
func (s *Service) Machine(ctx context.Context, id kernel.MachineID) (*domain.Machine, error) {
	m, _, err := s.read.GetMachine(ctx, id)
	return m, err
}

// OwnedMachines reads o's machines outside a Tx, revoked ones included, in
// id order.
func (s *Service) OwnedMachines(ctx context.Context, o kernel.OwnerID) ([]*domain.Machine, error) {
	return s.read.ListMachines(ctx, o)
}

// MachineAt reads machine id on snapshot sn (or outside a Tx when sn is nil).
func (s *Service) MachineAt(ctx context.Context, sn store.Snapshot, id kernel.MachineID) (*domain.Machine, error) {
	m, _, err := s.read.At(sn).GetMachine(ctx, id)
	return m, err
}

// OwnedMachinesAt reads o's machines on snapshot sn (or outside a Tx when sn is nil).
func (s *Service) OwnedMachinesAt(ctx context.Context, sn store.Snapshot, o kernel.OwnerID) ([]*domain.Machine, error) {
	return s.read.At(sn).ListMachines(ctx, o)
}

// ListMachines returns the status of every machine p owns.
func (s *Service) ListMachines(ctx context.Context, p kernel.Principal) (out []domain.StatusView, err error) {
	err = s.read.Snapshot(ctx, func(r Reader) error {
		ms, err := r.ListMachines(ctx, p.Owner)
		if err != nil {
			return err
		}
		out = make([]domain.StatusView, 0, len(ms))
		for _, m := range ms {
			_, hv, err := s.view(ctx, r, m)
			if err != nil {
				return err
			}
			out = append(out, domain.Status(m, hv))
		}
		return nil
	})
	return out, err
}

// GetStatus returns one machine's status; a machine owner does not own
// reads as ErrNotOwner, never revealing that it exists.
func (s *Service) GetStatus(ctx context.Context, owner kernel.OwnerID, id kernel.MachineID) (v domain.StatusView, err error) {
	err = s.read.Snapshot(ctx, func(r Reader) error {
		m, _, err := s.owned(ctx, r, owner, id)
		if err != nil {
			return err
		}
		_, hv, err := s.view(ctx, r, m)
		if err != nil {
			return err
		}
		v = domain.Status(m, hv)
		return nil
	})
	return v, err
}

func (s *Service) RenameMachine(ctx context.Context, p kernel.Principal, id kernel.MachineID, name string) error {
	return s.do(ctx, func(tx Tx) error {
		m, ver, err := s.owned(ctx, tx, p.Owner, id)
		if err != nil {
			return err
		}
		if _, err := m.Rename(name); err != nil {
			return err
		}
		tx.Emit(MachineTopic(id))
		return tx.SaveMachine(m, ver)
	})
}
