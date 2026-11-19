package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// RequestCancel records a stop request at at. On an ended or already
// cancelling execution it is a no-op (changed false) and emits nothing.
func (e *Execution) RequestCancel(r CancelReason, at time.Time) (ev CancelRequested, changed bool, err error) {
	if !r.valid() {
		return CancelRequested{}, false, fmt.Errorf("%w: cancel reason %q", ErrInvalidExecution, r)
	}
	if e.s.State != StateLive {
		return CancelRequested{}, false, nil
	}
	e.s.State, e.s.CancelReason, e.s.CancelRequestedAt = StateStopping, r, at
	return CancelRequested{ExecID: e.s.ID, Reason: r, WorkItemID: e.s.Work}, true, nil
}

// ResultShown reports whether o, how e ended, is an end the model has
// already read, so no notice tells it again (old Seen, local_executions.go
// Finish): the result of its own stop (ModelStop) showed it, or a read of
// the command returned its exit.
func (e *Execution) ResultShown(o Outcome) bool {
	return e.s.CancelReason == ModelStop && o.Status == Cancelled || e.s.Read.Exit
}

// BeginRead marks reader as reading e's command, so e's end waits for its
// result to commit. A tool execution that has ended takes no reader.
func (e *Execution) BeginRead(reader kernel.ExecID) error {
	if e.s.Kind != KindTool || reader == "" {
		return fmt.Errorf("%w: read of a %s execution", ErrInvalidExecution, e.s.Kind)
	}
	if e.IsEnded() {
		return ErrAlreadyEnded
	}
	e.s.Read.Reader = reader
	return nil
}

// RecordRead commits reader's read of e's command up to offset, with its
// exit when it saw one, and ends reader's mark. The offset never goes
// back; a read committed after e ended changes nothing.
func (e *Execution) RecordRead(reader kernel.ExecID, offset int64, exit bool) bool {
	if e.s.Kind != KindTool || e.IsEnded() {
		return false
	}
	e.s.Read.Offset = max(e.s.Read.Offset, offset)
	e.s.Read.Exit = e.s.Read.Exit || exit
	if e.s.Read.Reader == reader {
		e.s.Read.Reader = ""
	}
	return true
}

// KeepNotice makes a model's stop that could not show e's end an ordinary
// stop, so the end, whenever it comes, notifies as the user's stop would.
// It reports whether e changed: only a stopping e under ModelStop does.
func (e *Execution) KeepNotice() bool {
	if e.s.State != StateStopping || e.s.CancelReason != ModelStop {
		return false
	}
	e.s.CancelReason = UserStop
	return true
}

// End ends e with o and result. head is the stream head including the Seal
// written in the same Tx; only the holder of e's fence at the head's gen
// may end it. A question has no stream and no holder: head and lease are
// ignored and the version CAS of its Save, under its root's lock, admits
// one end.
func (e *Execution) End(head StreamHead, lease kernel.LeaseRef, o Outcome, result ResultRef, at time.Time) (ExecutionEnded, error) {
	switch {
	case e.IsEnded():
		return ExecutionEnded{}, ErrAlreadyEnded
	case !e.Streamed():
	case lease.Key != e.s.FenceKey:
		return ExecutionEnded{}, fmt.Errorf("%w: lease %q, execution %q", ErrFenceMismatch, lease.Key, e.s.FenceKey)
	case lease.Gen != head.Gen:
		return ExecutionEnded{}, fmt.Errorf("%w: gen %d, head %d", ErrStaleGen, lease.Gen, head.Gen)
	case !head.Sealed:
		return ExecutionEnded{}, fmt.Errorf("%w: end without seal", ErrInvalidExecution)
	}
	if err := o.Validate(); err != nil {
		return ExecutionEnded{}, err
	}
	e.s.State, e.s.Outcome, e.s.EndedAt = StateEnded, o, at
	e.s.Result = ResultRef{Inline: append([]byte(nil), result.Inline...), Ref: result.Ref}
	return ExecutionEnded{
		ExecID: e.s.ID, Parent: e.s.Parent, Root: e.s.Root,
		Outcome: o, Delivery: e.s.Delivery, EndedAt: at,
	}, nil
}

// ClaimDelivery marks the ended result delivered along route, which must
// be DeliveryRoute(e, parent). Delivered is final.
func (e *Execution) ClaimDelivery(parent *Execution, route Route) (ResultDelivered, error) {
	switch {
	case e.s.State == StateDelivered:
		return ResultDelivered{}, ErrAlreadyDelivered
	case e.s.State != StateEnded:
		return ResultDelivered{}, ErrNotEnded
	}
	if want := DeliveryRoute(e, parent); route != want {
		return ResultDelivered{}, fmt.Errorf("%w: got %s, want %s", ErrRouteMismatch, route, want)
	}
	e.s.State, e.s.Route = StateDelivered, route
	return ResultDelivered{ExecID: e.s.ID, Route: route}, nil
}

// DeliveryRoute is where e's result goes: nowhere for a root, the inbox for
// background, the parent for foreground while the parent lives, else
// nowhere. A foreground child never goes to the inbox.
func DeliveryRoute(e *Execution, parent *Execution) Route {
	switch {
	case e.s.Parent == "" || parent == nil:
		return ToNone
	case e.s.Delivery == Background:
		return ToInbox
	case !parent.IsEnded():
		return ToParent
	}
	return ToNone
}

// CanAccess authorizes on the Owner column only.
func CanAccess(e *Execution, owner kernel.OwnerID) bool { return e.s.Placement.Owner == owner }

// PurgeableAt is when a delivered execution may be purged; ok is false
// before Delivered.
func PurgeableAt(e *Execution) (at time.Time, ok bool) {
	if e.s.State != StateDelivered {
		return time.Time{}, false
	}
	return e.s.EndedAt.Add(StreamTTL), true
}
