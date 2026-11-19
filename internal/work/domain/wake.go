package domain

import (
	"bytes"
	"fmt"
	"time"
)

// Wake only moves times earlier: Scheduled takes min(Due, at), Parked
// becomes Scheduled@at, Running takes min(RerunAt, at). WaitGen grows in
// every case, so a Running attempt cannot park past the wake.
func (it *Item) Wake(at time.Time) (ItemWoken, error) {
	s := &it.s
	switch s.State {
	case Scheduled:
		s.Due = earlier(s.Due, at)
		at = s.Due
	case Parked:
		s.State, s.Due = Scheduled, at
	case Running:
		s.RerunAt = earlier(s.RerunAt, at)
		at = s.RerunAt
	default:
		return ItemWoken{}, ErrTerminal
	}
	s.WaitGen++
	return ItemWoken{ItemID: s.ID, At: at, WaitGen: s.WaitGen}, nil
}

// Keeps answers an Enqueue of payload under the key this item holds. Under
// KeepKey another payload is ErrConflict and an ended item is kept as it
// is (true); otherwise the caller wakes the item to the Enqueue's Due, and
// the item keeps its own payload.
func (it *Item) Keeps(payload []byte) (bool, error) {
	s := &it.s
	if !s.Spec.KeepKey {
		return false, nil
	}
	if !bytes.Equal(s.Payload, payload) {
		return false, ErrConflict
	}
	return s.State.Terminal(), nil
}

// Reschedule sets the time exactly: Due for Scheduled, Scheduled@at for
// Parked, RerunAt for Running (the last write wins). WaitGen grows only
// when Running.
func (it *Item) Reschedule(at time.Time) (ItemRescheduled, error) {
	s := &it.s
	switch s.State {
	case Scheduled:
		s.Due = at
	case Parked:
		s.State, s.Due = Scheduled, at
	case Running:
		s.RerunAt = at
		s.WaitGen++
	default:
		return ItemRescheduled{}, ErrTerminal
	}
	return ItemRescheduled{ItemID: s.ID, At: at, WaitGen: s.WaitGen}, nil
}

// Void ends a never-started Scheduled item at once. Work keeps no
// business cancel (D-r4-2): any other live item is ErrNotVoidable and keeps
// its state, so the caller wakes it instead; a terminal one is ErrTerminal.
func (it *Item) Void(now time.Time) (ItemTerminated, error) {
	s := &it.s
	switch {
	case s.State.Terminal():
		return ItemTerminated{}, ErrTerminal
	case s.State != Scheduled || s.No != 0:
		return ItemTerminated{}, fmt.Errorf("%w: state %v, attempt %d", ErrNotVoidable, s.State, s.No)
	}
	s.State, s.EndedAt = Cancelled, now
	return it.terminated(), nil
}

// earlier returns the earlier of a and b; a zero a means unset.
func earlier(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}
