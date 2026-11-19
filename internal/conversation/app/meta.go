package app

import (
	"context"

	"github.com/mochyai/mochy/internal/conversation/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// SetTitle sets a branch title; a lost meta CAS rereads and reruns.
type SetTitle struct{ deps Deps }

func NewSetTitle(d Deps) SetTitle { return SetTitle{deps: d} }

func (u SetTitle) Do(ctx context.Context, owner kernel.OwnerID, b kernel.BranchID, t domain.Title) error {
	return retry(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos) error {
		m, err := loadMeta(ctx, r, owner, b)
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
	return retry(ctx, u.deps, domain.ErrMetaVersionConflict, func(r Repos) error {
		m, err := loadMeta(ctx, r, owner, b)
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

func loadMeta(ctx context.Context, r Repos, owner kernel.OwnerID, b kernel.BranchID) (domain.BranchMeta, error) {
	v, err := r.Branches().WriteView(ctx, b)
	if err != nil {
		return domain.BranchMeta{}, err
	}
	return writable(ctx, r, v, owner)
}

func saveMeta(ctx context.Context, r Repos, m domain.BranchMeta, f wire.Fact) error {
	if err := r.Metas().Save(ctx, m); err != nil {
		return err
	}
	return r.Facts().Publish(ctx, f)
}
