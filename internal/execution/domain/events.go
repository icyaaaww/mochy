package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// Event is a domain event of an Execution.
type Event interface {
	ExecutionID() kernel.ExecID
}

// ExecutionStarted is emitted by Start.
type ExecutionStarted struct {
	ExecID          kernel.ExecID
	Kind            Kind
	Parent          kernel.ExecID
	Root            kernel.ExecID
	Owner           kernel.OwnerID
	Branch          kernel.BranchID
	RootRun         kernel.RunID
	Delivery        Delivery
	WorkItemID      workdomain.ItemID
	FenceKey        string
	CancelRequested bool
}

// DeliveryChanged is emitted by SetDelivery. Handoff is true when this
// change bound the work item.
type DeliveryChanged struct {
	ExecID     kernel.ExecID
	From, To   Delivery
	WorkItemID workdomain.ItemID
	Handoff    bool
}

// CancelRequested is emitted by RequestCancel. When WorkItemID is set the
// caller cancels that work item in the same Tx.
type CancelRequested struct {
	ExecID     kernel.ExecID
	Reason     CancelReason
	WorkItemID workdomain.ItemID
}

// ExecutionEnded is the event of an ended execution. It carries no
// Route: a foreground child's route depends on whether its parent ends later.
type ExecutionEnded struct {
	ExecID   kernel.ExecID
	Parent   kernel.ExecID
	Root     kernel.ExecID
	Outcome  Outcome
	Delivery Delivery
	EndedAt  time.Time
}

// ResultDelivered is emitted by ClaimDelivery.
type ResultDelivered struct {
	ExecID kernel.ExecID
	Route  Route
}

func (e ExecutionStarted) ExecutionID() kernel.ExecID { return e.ExecID }
func (e DeliveryChanged) ExecutionID() kernel.ExecID  { return e.ExecID }
func (e CancelRequested) ExecutionID() kernel.ExecID  { return e.ExecID }
func (e ExecutionEnded) ExecutionID() kernel.ExecID   { return e.ExecID }
func (e ResultDelivered) ExecutionID() kernel.ExecID  { return e.ExecID }
