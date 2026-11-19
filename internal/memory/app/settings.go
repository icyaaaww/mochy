package app

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
)

// setRetries bounds re-reads after a lost switch CAS: a concurrent writer
// of the same row set the same value or the other one.
const setRetries = 3

// SettingsService is the user's memory_enabled switch.
type SettingsService struct{ tx txRepos }

func NewSettingsService(db store.DB, b Binder) *SettingsService {
	return &SettingsService{tx: txRepos{db, b}}
}

// Get reads the stored switch; a missing row is off.
func (s *SettingsService) Get(ctx context.Context, p kernel.Principal) (domain.MemorySettings, error) {
	var st domain.MemorySettings
	err := s.tx.do(ctx, func(r Repos) (err error) {
		st, _, err = r.Settings.Get(ctx, p.Owner)
		return err
	})
	return st, err
}

// SetEnabled stores the switch; an unchanged switch writes nothing.
func (s *SettingsService) SetEnabled(ctx context.Context, p kernel.Principal, on bool) (domain.MemorySettings, error) {
	var cur domain.MemorySettings
	var err error
	for range setRetries {
		err = s.tx.do(ctx, func(r Repos) (err error) {
			cur, err = setEnabledIn(ctx, r, p.Owner, on)
			return err
		})
		if !errors.Is(err, ErrVersionConflict) {
			break
		}
	}
	return cur, err
}

// SetEnabledIn is SetEnabled inside the caller's tx, so the switch commits
// with the caller's other writes; a lost CAS is ErrVersionConflict, left to
// the caller to redo.
func (s *SettingsService) SetEnabledIn(ctx context.Context, tx store.Tx, p kernel.Principal, on bool) (domain.MemorySettings, error) {
	return setEnabledIn(ctx, s.tx.b(tx), p.Owner, on)
}

func setEnabledIn(ctx context.Context, r Repos, o kernel.OwnerID, on bool) (domain.MemorySettings, error) {
	st, v, err := r.Settings.Get(ctx, o)
	if err != nil {
		return st, err
	}
	next, changed := st.SetEnabled(on)
	if !changed {
		return next, nil
	}
	return next, r.Settings.Save(ctx, next, v)
}
