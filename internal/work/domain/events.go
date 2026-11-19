package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Event is one domain event returned by an Item command.
type Event interface{ workEvent() }

// ItemEnqueued: a new item was created.
type ItemEnqueued struct {
	ItemID   ItemID
	Kind     KindName
	Key      DedupeKey
	FenceKey string
	Due      time.Time
}

// AttemptStarted: Claim or TakeOver opened attempt No; app fills
// AttemptInput from it.
type AttemptStarted struct {
	ItemID   ItemID
	No       AttemptNo
	Lease    kernel.LeaseRef
	Holder   HolderID
	Deadline time.Time
}

// AttemptEnded drives the attempt-end reactions in the same Tx. Lease is the lease of the attempt that ended (the old one on
// takeover); usage keys an attempt by (Lease.Key, Lease.Gen).
type AttemptEnded struct {
	ItemID    ItemID
	Kind      KindName
	No        AttemptNo
	Lease     kernel.LeaseRef
	Outcome   Outcome
	EndedAt   time.Time
	NextState ItemState
}

// ByWork reports an end work made itself rather than the owner's handler:
// a takeover (Abandoned), a timeout, or the move to Dead once the retry
// budget is spent (D-r1-5).
func (e AttemptEnded) ByWork() bool {
	return e.Outcome.Kind == OutcomeAbandoned || e.Outcome.Kind == OutcomeTimedOut || e.NextState == Dead
}

// ItemWoken: Wake moved Due (Scheduled) or RerunAt (Running) earlier. At is
// the effective time.
type ItemWoken struct {
	ItemID  ItemID
	At      time.Time
	WaitGen WaitGen
}

// ItemRescheduled: Reschedule set Due (Scheduled) or RerunAt (Running).
type ItemRescheduled struct {
	ItemID  ItemID
	At      time.Time
	WaitGen WaitGen
}

// ItemTerminated: the item entered a terminal state; retention starts and
// the Terminal hook runs for Dead and Cancelled.
type ItemTerminated struct {
	ItemID   ItemID
	Kind     KindName
	FenceKey string
	State    ItemState
	// TimedOut: the last attempt ran out of time.
	TimedOut bool
}

func (ItemEnqueued) workEvent()    {}
func (AttemptStarted) workEvent()  {}
func (AttemptEnded) workEvent()    {}
func (ItemWoken) workEvent()       {}
func (ItemRescheduled) workEvent() {}
func (ItemTerminated) workEvent()  {}
