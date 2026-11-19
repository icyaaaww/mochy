package domain

import (
	"errors"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
)

type SendDecision string

const (
	SendAdmit   SendDecision = "admit"
	SendEnqueue SendDecision = "enqueue"
)

// DecideSend admits a run on an idle branch and queues the message on a
// busy one, where the active run absorbs it.
func DecideSend(active *Record, branch convdomain.BranchStatus) (SendDecision, error) {
	err := CheckSlot(active, branch)
	switch {
	case err == nil:
		return SendAdmit, nil
	case errors.Is(err, ErrSlotBusy):
		return SendEnqueue, nil
	}
	return "", err
}

// CanContinue allows a continue run when the branch is idle and its tail
// is anything but a complete text-only assistant turn: an incomplete turn,
// a call or a result, a user turn (docs-3#2). It reads the branch only,
// never how a run ended; an empty branch has nothing to continue. active
// is the branch's run holding the slot, nil when none does.
func CanContinue(tail convdomain.Tail, active *Record) error {
	switch {
	case active != nil && !active.Ended():
		return ErrSlotBusy
	case tail.Empty || tail.Ended():
		return ErrNotContinuable
	}
	return nil
}

type WakeDecision string

const (
	WakeAdmit  WakeDecision = "admit"
	WakeAbsorb WakeDecision = "absorb"
	WakeNone   WakeDecision = "none"
)

// WakeState is what a wake decision reads: the branch's active and last
// runs, the Seq of its newest pending inbox item (0 when none is pending),
// the highest Seq Last claimed, and whether a config to start with exists
// (an earliest pending Turn's, or Last's). Last's WokenFor bounds a wake
// run that failed before claiming anything.
type WakeState struct {
	Active      *Record
	Last        *Record
	Newest      int64
	LastClaimed int64
	HasConfig   bool
}

// DecideWake opens a wake run when the branch is idle and has inbox items
// waiting; a busy branch's run absorbs them. A branch with no config to
// start with is not woken: its items wait for the next user run
// (memory-1#23). A wake run that failed does not wake itself: only an item
// the store ordered after every item it claimed or was woken for opens the
// next one, so a
// run that fails on the same items never loops and no two processes'
// clocks are compared (commits-2#59). A stopped wake run does wake: the
// stop withdrew its turns, so what is left is task notices.
func DecideWake(s WakeState) WakeDecision {
	switch {
	case s.Newest == 0:
		return WakeNone
	case s.Active != nil && !s.Active.Ended():
		return WakeAbsorb
	case failedWake(s.Last) && s.Newest <= max(s.LastClaimed, s.Last.WokenFor):
		return WakeNone
	case !s.HasConfig && s.Last == nil:
		return WakeNone
	}
	return WakeAdmit
}

// failedWake is an ended wake run that failed, an exhausted budget
// included.
func failedWake(r *Record) bool {
	return r != nil && r.Kind == KindWake && r.Ended() && IsFailure(r.Outcome)
}
