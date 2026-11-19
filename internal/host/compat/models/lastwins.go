package models

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
)

// writeRetries bounds how often an unversioned write re-reads the row
// after losing its CAS to a concurrent writer.
const writeRetries = 3

// lastWins writes v, re-reading it while a concurrent writer wins the CAS:
// the old frontend sends no version and the old store kept none, so the
// later of two racing writes stays (old model_repo.go Update and Delete,
// provider_repo.go). A failed re-read ends it with that error.
func lastWins[V any](v V, reread func() (V, error), write func(V) error) error {
	for i := 1; ; i++ {
		err := write(v)
		if !errors.Is(err, modelapp.ErrConflict) || i == writeRetries {
			return err
		}
		if v, err = reread(); err != nil {
			return err
		}
	}
}

// modelNow and channelNow re-read the caller's model or channel by key.
func (d *deps) modelNow(ctx context.Context, owner kernel.OwnerID, key string) func() (modelapp.ModelView, error) {
	return func() (modelapp.ModelView, error) { return d.settings.ModelByKey(ctx, owner, key) }
}

func (d *deps) channelNow(ctx context.Context, owner kernel.OwnerID, key string) func() (modelapp.ChannelView, error) {
	return func() (modelapp.ChannelView, error) { return d.settings.ChannelByKey(ctx, owner, key) }
}
