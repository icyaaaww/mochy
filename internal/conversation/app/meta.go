package app

import (
	"context"

	actapp "github.com/mochyai/mochy/internal/activity/app"
	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// SetTitle sets a branch title; a lost meta CAS rereads and reruns.
type SetTitle struct{ deps Deps }

func NewSetTitle(d Deps) SetTitle { return SetTitle{deps: d} }

func (u SetTitle) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, t domain.Title) error {
	return retryListing(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos, l *actapp.Listing) error {
		m, err := loadMeta(ctx, r, l, owner, b)
		if err != nil {
			return err
		}
		ev, err := m.SetTitle(t)
		if err != nil || ev == nil {
			return err
		}
		return saveMeta(ctx, r, m, *ev)
	})
}

// SetPinned pins or unpins a branch; a lost meta CAS rereads and reruns.
type SetPinned struct{ deps Deps }

func NewSetPinned(d Deps) SetPinned { return SetPinned{deps: d} }

func (u SetPinned) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, on bool) error {
	at := u.deps.Clock.Now()
	return retryListing(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos, l *actapp.Listing) error {
		m, err := loadMeta(ctx, r, l, owner, b)
		if err != nil {
			return err
		}
		ev, err := m.SetPinned(on, at)
		if err != nil || ev == nil {
			return err
		}
		return saveMeta(ctx, r, m, *ev)
	})
}

func loadMeta(ctx context.Context, r Repos, l *actapp.Listing, owner kernel.OwnerID, b kernel.BranchID) (domain.BranchMeta, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	m, err := writable(ctx, r, v, owner)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	// Checked after writable (which checks owner and Deleted first) so deleted
	// visible branches still report ErrBranchDeleted while hidden branches
	// report ErrBranchNotFound.
	visible, err := l.BranchVisible(ctx, owner, b)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	if !visible {
		return domain.BranchMeta{}, domain.ErrBranchNotFound
	}
	return m, nil
}

func saveMeta(ctx context.Context, r Repos, m domain.BranchMeta, f wire.Fact) error {
	if err := r.Metas().Save(ctx, m); err != nil {
		return err
	}
	return r.Facts().Publish(ctx, f)
}
