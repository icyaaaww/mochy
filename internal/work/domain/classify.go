package domain

import "time"

// Classify decides the state after the current attempt of a Running item
// ends with out, and the Due when that state is Scheduled. In order:
//  1. Cancelled ends Cancelled.
//  2. A non-retryable Failed ends Dead. Abandoned, TimedOut and a
//     retryable Failed spend one retry of the item's MaxAttempts:
//     Scheduled after Backoff while retries are left, Dead once they would
//     exceed it.
//  3. Otherwise the earlier of Next and RerunAt (when WaitGen moved since
//     the claim) schedules a rerun; with neither, Succeeded and Parked keep
//     their state and Yielded goes to Scheduled@now.
func Classify(out Outcome, it *Item, now time.Time) (ItemState, time.Time) {
	s := &it.s
	switch {
	case out.Kind == OutcomeCancelled:
		return Cancelled, time.Time{}
	case out.Kind.failure():
		failures := s.Failures + 1
		if !out.spendsRetry() || failures > s.Spec.MaxAttempts {
			return Dead, time.Time{}
		}
		return Scheduled, now.Add(Backoff(s.Spec.Backoff, failures, s.ID))
	}
	var at time.Time
	if out.Next != nil {
		at = *out.Next
	}
	woken := s.Attempt != nil && s.WaitGen != s.Attempt.WaitGenAtClaim && !s.RerunAt.IsZero()
	if woken && (at.IsZero() || s.RerunAt.Before(at)) {
		at = s.RerunAt
	}
	switch {
	case !at.IsZero():
		return Scheduled, at
	case out.Kind == OutcomeSucceeded:
		return Succeeded, time.Time{}
	case out.Kind == OutcomeParked:
		return Parked, time.Time{}
	}
	return Scheduled, now
}
