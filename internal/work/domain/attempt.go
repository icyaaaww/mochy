package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Claim starts attempt No+1 of a due Scheduled item under lease, a fresh
// Acquire of its FenceKey whose Gen is above every earlier attempt's.
func (it *Item) Claim(lease kernel.LeaseRef, holder HolderID, now time.Time) (AttemptStarted, error) {
	s := &it.s
	switch {
	case s.State.Terminal():
		return AttemptStarted{}, ErrTerminal
	case s.State != Scheduled:
		return AttemptStarted{}, fmt.Errorf("%w: state %v", ErrNotClaimable, s.State)
	case s.Due.After(now):
		return AttemptStarted{}, ErrNotDue
	}
	if err := it.checkNewLease(lease, s.LastGen); err != nil {
		return AttemptStarted{}, err
	}
	return it.start(lease, holder, now), nil
}

// TakeOver replaces the expired attempt of a Running item. The caller has
// judged the old lease expired and Acquired lease. The old attempt is
// recorded as Abandoned under its own lease; then attempt No+1 starts, or
// the item goes Dead when the budget is spent.
func (it *Item) TakeOver(lease kernel.LeaseRef, holder HolderID, now time.Time) ([]Event, error) {
	s := &it.s
	switch {
	case s.State.Terminal():
		return nil, ErrTerminal
	case s.State != Running:
		return nil, fmt.Errorf("%w: state %v", ErrNotClaimable, s.State)
	}
	if err := it.checkNewLease(lease, s.Attempt.Lease.Gen); err != nil {
		return nil, err
	}
	evs := it.finish(Outcome{Kind: OutcomeAbandoned, Retryable: true}, now)
	if s.State.Terminal() {
		return evs, nil
	}
	return append(evs, it.start(lease, holder, now)), nil
}

// Progress records that the attempt under lease committed progress of its
// own: the item's failures count from zero again, as after a success, so
// an owner whose one attempt runs long and commits on the way does not
// add an interruption between commits to one before them. It reports
// whether the count changed; lease must equal the attempt's lease.
func (it *Item) Progress(lease kernel.LeaseRef) (bool, error) {
	if err := it.current(lease); err != nil {
		return false, err
	}
	changed := it.s.Failures > 0
	it.s.Failures = 0
	return changed, nil
}

// End closes the current attempt. lease must equal the attempt's lease.
func (it *Item) End(lease kernel.LeaseRef, out Outcome, now time.Time) ([]Event, error) {
	if err := it.current(lease); err != nil {
		return nil, err
	}
	if err := ValidateOutcome(out); err != nil {
		return nil, err
	}
	return it.finish(out, now), nil
}

// current checks that lease is the lease of the item's running attempt.
func (it *Item) current(lease kernel.LeaseRef) error {
	s := &it.s
	switch {
	case s.State.Terminal():
		return ErrTerminal
	case s.State != Running:
		return fmt.Errorf("%w: item is %v", ErrStaleAttempt, s.State)
	case lease.Key != s.FenceKey:
		return ErrFenceMismatch
	case lease.Gen != s.Attempt.Lease.Gen:
		return fmt.Errorf("%w: gen %d, current %d", ErrStaleAttempt, lease.Gen, s.Attempt.Lease.Gen)
	}
	return nil
}

func (it *Item) checkNewLease(lease kernel.LeaseRef, lastGen int64) error {
	if lease.Key != it.s.FenceKey {
		return ErrFenceMismatch
	}
	if lease.Gen <= lastGen {
		return fmt.Errorf("%w: gen %d not above %d", ErrStaleAttempt, lease.Gen, lastGen)
	}
	return nil
}

func (it *Item) start(lease kernel.LeaseRef, holder HolderID, now time.Time) AttemptStarted {
	s := &it.s
	s.No++
	s.LastGen = lease.Gen
	s.State = Running
	s.RerunAt = time.Time{}
	var deadline time.Time
	if s.Spec.Timeout > 0 {
		deadline = now.Add(s.Spec.Timeout)
	}
	s.Attempt = &Attempt{
		No: s.No, Lease: lease, Holder: holder, StartedAt: now,
		WaitGenAtClaim: s.WaitGen, Deadline: deadline,
	}
	return AttemptStarted{
		ItemID: s.ID, No: s.No, Lease: lease, Holder: holder,
		Deadline: s.Attempt.Deadline,
	}
}

func (it *Item) finish(out Outcome, now time.Time) []Event {
	s := &it.s
	next, due := Classify(out, it, now)
	ended := AttemptEnded{
		ItemID: s.ID, Kind: s.Kind, No: s.No, Lease: s.Attempt.Lease,
		Outcome: out, EndedAt: now, NextState: next,
	}
	if out.spendsRetry() {
		s.Failures++
	} else if !out.Kind.failure() {
		s.Failures = 0
	}
	s.State, s.Attempt, s.RerunAt = next, nil, time.Time{}
	if next == Scheduled {
		s.Due = due
	}
	evs := []Event{ended}
	if next.Terminal() {
		s.EndedAt = now
		t := it.terminated()
		t.TimedOut = out.Kind == OutcomeTimedOut
		evs = append(evs, t)
	}
	return evs
}

func (it *Item) terminated() ItemTerminated {
	return ItemTerminated{ItemID: it.s.ID, Kind: it.s.Kind, FenceKey: it.s.FenceKey, State: it.s.State}
}
