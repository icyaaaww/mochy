package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type (
	// Kind labels an execution for display and retention; rules fork on it
	// only for FenceKeyOf, the work-item requirement and a question's end.
	Kind string
	// Delivery is foreground or background.
	Delivery string
	// Route is where an ended result goes, derived at claim time.
	Route string
	// Status is the final status of an Outcome.
	Status string
	// CancelReason says why a cancel was requested.
	CancelReason string
	// State is the lifecycle state of an Execution.
	State string
)

const (
	KindRun     Kind = "run"
	KindTool    Kind = "tool"
	KindCommand Kind = "command"
	// KindQuestion is a question or approval the run asked: a
	// foreground child without a work item, a stream or a lease, ended by
	// a version CAS under its root's lock.
	KindQuestion Kind = "question"

	Foreground Delivery = "foreground"
	Background Delivery = "background"

	ToParent Route = "to_parent"
	ToInbox  Route = "to_inbox"
	ToNone   Route = "to_none"

	Completed   Status = "completed"
	Cancelled   Status = "cancelled"
	Failed      Status = "failed"
	Interrupted Status = "interrupted"
	// TimedOut: the execution ran past its time limit.
	TimedOut Status = "timed_out"

	UserStop      CancelReason = "user_stop"
	ParentCascade CancelReason = "parent_cascade"
	Superseded    CancelReason = "superseded"
	// Deleted: the branch or tree the execution writes was deleted.
	Deleted CancelReason = "deleted"
	// ModelStop: the model stopped a background tool call with TaskStop,
	// whose result shows the end it waits for (ResultShown). It stops the
	// process as the user's stop does, but is not the user's stop: no
	// queued turn is withdrawn.
	ModelStop CancelReason = "model_stop"

	StateLive State = "live"
	// StateStopping is the one cancel mark (D-r4-2); only execution writes
	// it.
	StateStopping  State = "stopping"
	StateEnded     State = "ended"
	StateDelivered State = "delivered"
)

// StreamTTL is how long a delivered execution's rows are kept after EndedAt.
const StreamTTL = time.Minute

func (k Kind) valid() bool {
	return k == KindRun || k == KindTool || k == KindCommand || k == KindQuestion
}

func (d Delivery) valid() bool { return d == Foreground || d == Background }

func (r CancelReason) valid() bool {
	return r == UserStop || r == ParentCascade || r == Superseded || r == Deleted || r == ModelStop
}

// stopReasons pairs each cancel reason with its stop cause's reason, one
// to one, so a cause says which stop it was (StoppedBy).
var stopReasons = map[CancelReason]StopReason{
	UserStop: StopUser, ModelStop: StopModel, Deleted: StopDeleted,
	Superseded: StopSuperseded, ParentCascade: StopParent,
}

// Stop is r as the one stop cause, Stopped of its reason.
func (r CancelReason) Stop() error {
	if s, ok := stopReasons[r]; ok {
		return Stopped(s)
	}
	return Stopped(StopParent)
}

// StoppedBy is the cancel reason whose Stop cause is the one err carries,
// "" when err is not a stop: an end that read no stop record, because the
// stop's Tx was redone or never committed, still knows which stop it was.
func StoppedBy(err error) CancelReason {
	if s := StopReasonOf(err); s != "" {
		for r, k := range stopReasons {
			if k == s {
				return r
			}
		}
	}
	return ""
}

// ValidCancelReason reports whether r is a known cancel reason.
func ValidCancelReason(r CancelReason) bool { return r.valid() }

// IsUserStop reports whether r is the user's own stop, the only reason
// whose end withdraws the branch's queued turns.
func (r CancelReason) IsUserStop() bool { return r == UserStop }

// Placement is where an execution lives, written at Start and immutable.
// Follow, GetStatus and Lineage authorize on these columns only.
type Placement struct {
	Owner   kernel.OwnerID
	Branch  kernel.BranchID
	RootRun kernel.RunID
}

// Driver says what drives an execution: its work item, or (Work empty) the
// current attempt of its parent. FenceKey is the stream's lease key.
type Driver struct {
	Work     workdomain.ItemID
	FenceKey string
}

// FenceKeyOf is the stream fence key of a new execution: a run, delegated
// or not, is fenced by the writer key of the branch it writes, tool and
// command by their own exec key, which can be handed over on backgrounding.
func FenceKeyOf(k Kind, b kernel.BranchID, id kernel.ExecID) string {
	if k == KindRun {
		return kernel.WriterKey(b)
	}
	return kernel.ExecFenceKey(id)
}

// Outcome is how an execution ended. FailureKind is set for Failed,
// Interrupted and TimedOut only.
type Outcome struct {
	Status      Status
	FailureKind runevent.FailureKind
	Reason      string
}

// Validate rejects an unknown status.
func (o Outcome) Validate() error {
	switch o.Status {
	case Completed, Cancelled, Failed, Interrupted, TimedOut:
		return nil
	}
	return fmt.Errorf("%w: status %q", ErrInvalidOutcome, o.Status)
}

// InterruptedOutcome is the outcome of an execution closed because its
// driver is gone.
func InterruptedOutcome(reason string) Outcome {
	return Outcome{Status: Interrupted, FailureKind: runevent.FailureInterrupted, Reason: reason}
}

// LostOutcome is the outcome of a background execution whose holder
// stopped responding and whose work item was given up: the model reads its
// reason as the task's notice, so it says the result is gone.
func LostOutcome(id kernel.ExecID, tool string) Outcome {
	return InterruptedOutcome(fmt.Sprintf("Background task %s (%s) was interrupted after its worker stopped responding. "+
		"Its result is unavailable; do not assume the tool finished successfully.", id, tool))
}

// TimedOutOutcome is the outcome of an execution whose driving work item
// gave up after an attempt ran out of time. It carries no FailureKind:
// clients render it as the internal failure (old ExecutionStatus).
func TimedOutOutcome(reason string) Outcome {
	return Outcome{Status: TimedOut, Reason: reason}
}

// ResultRef is an execution's result: its text inline, a reference, or
// both. The inline text has no bound of its own: each producer already
// bounds what it returns (a tool's own limits, a spilled preview, a
// sub-agent's report), the conversation stores the same text unbounded,
// and the old system kept a call's output whole. A bound here only turned
// an oversized but valid result into a failed run.
type ResultRef struct {
	Inline []byte
	Ref    string
}

// EdgeRow is one lineage edge projected from an Execution row.
type EdgeRow struct {
	Root     kernel.ExecID
	Parent   kernel.ExecID
	Child    kernel.ExecID
	Owner    kernel.OwnerID
	Branch   kernel.BranchID
	RootRun  kernel.RunID
	Delivery Delivery
	State    State
	HasWork  bool
}
