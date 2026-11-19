package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/usage/domain"
)

// MarkInterrupted closes the Open records of an abandoned attempt. It runs
// in the attempt-end Tx after gen moved on, so it passes no fence: the old
// lease would always fail the check. An interrupted record has no usage,
// so nothing is charged until a late Finish brings it.
type MarkInterrupted struct{}

func NewMarkInterrupted() *MarkInterrupted { return &MarkInterrupted{} }

// Do takes r bound to the attempt-end Tx and the abandoned attempt's
// lease. It fails only on storage errors.
func (MarkInterrupted) Do(ctx context.Context, r Repos, lease kernel.LeaseRef, at time.Time) error {
	attempt := domain.AttemptIDOf(lease)
	open, err := r.Records().OpenByAttempt(ctx, attempt)
	if err != nil {
		return err
	}
	var all []domain.RollupDelta
	for _, v := range open {
		t, err := update(ctx, r.Records(), v.Record, v.Version, func(rec *domain.UsageRecord) (domain.Change, bool, error) {
			return rec.Interrupt(attempt, at)
		})
		if err != nil {
			return err
		}
		if t != nil {
			all = append(all, domain.RollupDeltas(*t)...)
		}
	}
	if len(all) == 0 {
		return nil
	}
	return r.Rollups().Apply(ctx, all)
}
