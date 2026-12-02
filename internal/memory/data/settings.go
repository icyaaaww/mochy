package data

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/memory/app"
	"github.com/mochyai/mochy/internal/memory/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// settings implements app.SettingsRepo on memory_settings inside one Tx.
// The epoch and reset columns are no longer written: a new row has them
// zero, an existing one keeps them.
type settings struct {
	tx    store.Tx
	hints store.Hints
}

var _ app.SettingsRepo = settings{}

func (r settings) Get(_ context.Context, o kernel.OwnerID) (domain.MemorySettings, uint64, error) {
	var (
		enabled bool
		model   string
		ver     int64
	)
	err := query.Of(r.tx).QueryRow(`SELECT enabled, model, version FROM memory_settings WHERE owner = ?`, string(o)).Scan(&enabled, &model, &ver)
	if errors.Is(err, store.ErrNotFound) {
		return domain.NewSettings(o), 0, nil
	}
	if err != nil {
		return domain.MemorySettings{}, 0, fmt.Errorf("memory: settings %s: %w", o, err)
	}
	return domain.RestoreSettings(o, enabled, model), uint64(ver), nil
}

// Save inserts at base 0 and otherwise rewrites the row at base; a lost CAS
// is app.ErrVersionConflict. The pref Hint is registered in the same Tx.
func (r settings) Save(_ context.Context, s domain.MemorySettings, base uint64) error {
	var (
		res query.Result
		err error
	)
	if base == 0 {
		res, err = query.Of(r.tx).Exec(`INSERT INTO memory_settings (owner, enabled, model, epoch, reset_at, reset_head, version) VALUES (?, ?, ?, 0, NULL, 0, 1) ON CONFLICT DO NOTHING`,
			string(s.Owner()), s.Enabled(), s.Model())
	} else {
		res, err = query.Of(r.tx).Exec(`UPDATE memory_settings SET enabled = ?, model = ?, version = ? WHERE owner = ? AND version = ?`,
			s.Enabled(), s.Model(), int64(base+1), string(s.Owner()), int64(base))
	}
	if err != nil {
		return fmt.Errorf("memory: save settings %s: %w", s.Owner(), err)
	}
	if err := query.ExpectOne(res); err != nil {
		if errors.Is(err, store.ErrVersionConflict) {
			return fmt.Errorf("%w: settings %s at %d", app.ErrVersionConflict, s.Owner(), base)
		}
		return err
	}
	return publish(r.hints, r.tx, s.Owner())
}
