package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// EarlyStop is a stop request for a root execution that arrived before its
// Start. It is keyed by (Owner, ExecID), written once and consumed by Start.
type EarlyStop struct {
	Owner  kernel.OwnerID
	ExecID kernel.ExecID
	Reason CancelReason
}

// Start creates an execution. parent is nil for a root. stop is the
// consumed EarlyStop of a root, if any. A Start with an EarlyStop, or a
// foreground Start under a parent that is being cancelled, is created
// CancelRequested so nothing new runs after a stop.
func Start(id kernel.ExecID, k Kind, parent *Execution, at Placement, d Delivery, drv Driver, stop *EarlyStop, l Label) (*Execution, ExecutionStarted, error) {
	if err := checkStart(id, k, parent, at, d, drv, stop); err != nil {
		return nil, ExecutionStarted{}, err
	}
	s := Snapshot{
		ID: id, Kind: k, Root: id, Placement: at, FenceKey: drv.FenceKey,
		Work: drv.Work, Delivery: d, State: StateLive, Label: l,
	}
	if parent != nil {
		s.Parent, s.Root = parent.s.ID, parent.s.Root
	}
	switch {
	case stop != nil:
		s.State, s.CancelReason = StateStopping, stop.Reason
	case parent != nil && d == Foreground && parent.s.State == StateStopping:
		s.State, s.CancelReason = StateStopping, ParentCascade
	}
	ev := ExecutionStarted{
		ExecID: id, Kind: k, Parent: s.Parent, Root: s.Root,
		Owner: at.Owner, Branch: at.Branch, RootRun: at.RootRun,
		Delivery: d, WorkItemID: drv.Work, FenceKey: drv.FenceKey,
		CancelRequested: s.State == StateStopping,
	}
	return &Execution{s: s}, ev, nil
}

func checkStart(id kernel.ExecID, k Kind, parent *Execution, at Placement, d Delivery, drv Driver, stop *EarlyStop) error {
	switch {
	case id == "" || at.Owner == "" || drv.FenceKey == "" || !k.valid() || !d.valid():
		return fmt.Errorf("%w: id, owner, fence key, kind and delivery are required", ErrInvalidExecution)
	case stop != nil && parent != nil:
		return fmt.Errorf("%w: early stop on a child", ErrInvalidExecution)
	case stop != nil && (stop.Owner != at.Owner || stop.ExecID != id):
		return ErrPlacementMismatch
	case parent != nil && parent.IsEnded():
		return ErrParentEnded
	case parent != nil && (parent.s.Placement.Owner != at.Owner || parent.s.Placement.RootRun != at.RootRun):
		return ErrPlacementMismatch
	case drv.Work == "" && (d == Background || k == KindRun):
		return ErrWorkItemRequired
	case drv.Work == "" && drv.FenceKey != kernel.ExecFenceKey(id):
		return fmt.Errorf("%w: %q", ErrFenceKeyInvalid, drv.FenceKey)
	case k == KindQuestion && (parent == nil || d != Foreground || drv.Work != ""):
		return fmt.Errorf("%w: a question is a foreground child without a work item", ErrInvalidExecution)
	}
	return nil
}

// SetDelivery turns a Live foreground execution background. The same value
// again is a no-op (changed false). Without a bound work item, work must
// name the continuation enqueued in the same Tx, whose kind's FenceKey is
// e.FenceKey; binding it sets Handoff.
func (e *Execution) SetDelivery(parent *Execution, d Delivery, work workdomain.ItemID) (ev DeliveryChanged, changed bool, err error) {
	if !d.valid() {
		return DeliveryChanged{}, false, fmt.Errorf("%w: delivery %q", ErrInvalidExecution, d)
	}
	if work != "" && e.s.Work != "" && work != e.s.Work {
		return DeliveryChanged{}, false, ErrWorkItemBound
	}
	if d == e.s.Delivery {
		return DeliveryChanged{}, false, nil
	}
	switch {
	case d == Foreground:
		return DeliveryChanged{}, false, ErrDeliveryIrreversible
	case e.IsEnded():
		return DeliveryChanged{}, false, ErrAlreadyEnded
	case e.s.State == StateStopping:
		return DeliveryChanged{}, false, ErrCancelRequested
	case parent != nil && parent.IsEnded():
		return DeliveryChanged{}, false, ErrParentEnded
	case e.s.Work == "" && work == "":
		return DeliveryChanged{}, false, ErrWorkItemRequired
	}
	ev = DeliveryChanged{ExecID: e.s.ID, From: e.s.Delivery, To: d, WorkItemID: e.s.Work}
	if e.s.Work == "" {
		e.s.Work, ev.WorkItemID, ev.Handoff = work, work, true
	}
	e.s.Delivery = d
	return ev, true, nil
}
