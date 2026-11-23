package data

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// defaults implements app.DefaultsRepo on environment_owner_defaults;
// updated_at is UTC microseconds.
type defaults struct{ read, write run }

var _ app.DefaultsRepo = defaults{}

func (r defaults) Default(ctx context.Context, o kernel.OwnerID) (kernel.MachineID, bool, error) {
	var m string
	err := r.read(ctx, func(q query.Q) error {
		return q.QueryRow(`SELECT machine_id FROM environment_owner_defaults WHERE owner = ?`, string(o)).Scan(&m)
	})
	if errors.Is(err, store.ErrNotFound) {
		return "", false, nil
	}
	return kernel.MachineID(m), err == nil, err
}

func (r defaults) SetDefault(ctx context.Context, o kernel.OwnerID, m kernel.MachineID, at time.Time) error {
	return r.write(ctx, func(q query.Q) error {
		_, err := q.Exec(`INSERT INTO environment_owner_defaults (owner, machine_id, updated_at) VALUES (?, ?, ?)
ON CONFLICT (owner) DO UPDATE SET machine_id = excluded.machine_id, updated_at = excluded.updated_at`,
			string(o), string(m), at.UnixMicro())
		return err
	})
}
