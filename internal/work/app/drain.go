package app

import (
	"context"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/work/domain"
)

// Drain is the SIGTERM path. It turns draining on and closes Yield, so no
// new claim starts and handlers return Yielded at a committed boundary.
// When grace runs out it cancels the attempts still running with
// ErrDraining, without ending them: past the budget counts as a crash, so
// the host's Retire afterwards lets another process take them over and the
// next claim counts a retry (D-r2-9). It returns how many attempts did not yield within grace.
type Drain struct {
	Process *Process
}

func (u Drain) Do(ctx context.Context, grace time.Duration) int {
	slots := u.Process.beginDrain()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	forced, expired := 0, false
	for _, s := range slots {
		if !expired {
			select {
			case <-s.ended:
				continue
			case <-timer.C:
				expired = true
			case <-ctx.Done():
				expired = true
			}
		}
		select {
		case <-s.ended:
		default:
			forced++
			s.stop()
		}
	}
	for _, s := range slots {
		select {
		case <-s.ended:
		case <-ctx.Done():
			return forced
		}
	}
	return forced
}

// Purge is the handler of the built-in kind work.purge: it deletes terminal
// items past the retention each was enqueued with (none for Retention 0),
// with their attempt logs, then schedules itself again
// after Interval. The host enqueues it at startup under a fixed DedupeKey.
type Purge struct {
	Items    Items
	Kinds    *Registry
	Clock    kernel.Clock
	Interval time.Duration
	Limit    int
}

// PurgeKind is the kind name of the built-in purge job.
const PurgeKind domain.KindName = "work.purge"

func (u Purge) Handle(ctx context.Context, _ AttemptInput) domain.Outcome {
	now := u.Clock.Now()
	if _, err := u.Items.Purge(ctx, now, u.Kinds.Specs(), u.Limit); err != nil {
		return domain.Outcome{Kind: domain.OutcomeFailed, Retryable: true, Class: "store"}
	}
	next := now.Add(u.Interval)
	return domain.Outcome{Kind: domain.OutcomeSucceeded, Next: &next}
}
