package app

import (
	"context"
	"time"
)

const (
	// DefaultRetention keeps terminal Items.
	DefaultRetention = 7 * 24 * time.Hour
	// PresenceRetention keeps an expired presence row.
	PresenceRetention = time.Hour
)

// Purge runs the periodic inbox.purge job, one short Tx per table. Pending
// Items are never purged. Question rows are kept: whether one is pending
// is its question execution's state, which this purge does not read
// (D-r4-6).
type Purge struct {
	deps  Deps
	clock Clock
}

func NewPurge(d Deps, c Clock) *Purge { return &Purge{deps: d, clock: c} }

func (j *Purge) Do(ctx context.Context, retention time.Duration) error {
	now := j.clock.Now()
	steps := []func(Repos) (int, error){
		func(r Repos) (int, error) { return r.Items.PurgeTerminal(ctx, now.Add(-retention)) },
		func(r Repos) (int, error) { return r.Presence.PurgeExpired(ctx, now.Add(-PresenceRetention)) },
	}
	for _, step := range steps {
		if err := j.deps.inTx(ctx, func(r Repos) error { _, err := step(r); return err }); err != nil {
			return err
		}
	}
	return nil
}
