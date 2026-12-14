package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

type CallState uint8

const (
	CallQueuedState CallState = iota + 1
	CallDispatchedState
	CallCancelRequestedState
	CallEndedState
)

// Call is one bounded primitive sent to a machine. Its row is always stored,
// so a new holder can accept the result after a takeover (D-machine-4); its
// body is stored only when no reader waits for it in the receiving process.
type Call struct {
	id         CallID
	machine    kernel.MachineID
	route      RouteKind
	op         Op
	caller     kernel.LeaseRef
	sealed     SealedHeaders
	deadline   time.Time
	state      CallState
	dispEpoch  Epoch
	base       kernel.Seq
	baseSet    bool
	bodyHead   kernel.Seq
	bodyBytes  int64
	bodyEnded  bool
	outcome    Outcome
	dispatched bool
	endedAt    time.Time
	// durable: a deferred order no caller waits for, delivered whenever the
	// machine is connected until its deadline.
	durable bool
}

// NewCall queues a call on route. caller, the requester's lease, may be
// zero: the call is aborted once a set one is lost. sealed is the request
// headers already sealed.
func NewCall(id CallID, m *Machine, route Route, op Op, caller kernel.LeaseRef, sealed SealedHeaders, deadline time.Time) (*Call, CallQueued, error) {
	if _, err := kernel.ParseID[CallID](string(id)); err != nil {
		return nil, CallQueued{}, fmt.Errorf("%w: call id", ErrInvalid)
	}
	if m.Revoked() {
		return nil, CallQueued{}, ErrMachineRevoked
	}
	if err := m.caps.Supports(op.Kind); err != nil {
		return nil, CallQueued{}, err
	}
	if need, ok := minProto[op.Kind]; ok && m.proto.less(need) {
		return nil, CallQueued{}, fmt.Errorf("%w: %s requires protocol %d.%d (client %d.%d); upgrade the mochy client",
			ErrCapabilityMissing, op.Kind, need.Major, need.Minor, m.proto.Major, m.proto.Minor)
	}
	if caller != (kernel.LeaseRef{}) && (caller.Key == "" || caller.Gen <= 0) {
		return nil, CallQueued{}, ErrCallerInvalid
	}
	if (route.Kind != RouteLocal && route.Kind != RouteRemote) || deadline.IsZero() {
		return nil, CallQueued{}, fmt.Errorf("%w: route or deadline", ErrInvalid)
	}
	c := &Call{
		id: id, machine: m.id, route: route.Kind, op: op, caller: caller,
		sealed: sealed, deadline: deadline, state: CallQueuedState,
	}
	return c, CallQueued{CallID: id, MachineID: m.id}, nil
}

// CallRetention is how long an ended call and its body are kept past the
// later of its end and its deadline. A body's only reader is the consumer
// of the Invoke that made the call, or, after a takeover, one following
// its log: every call gets a fresh CallID, and nothing attaches to an
// ended call. A live consumer reads the End within one wake of the later
// of the two, by a hint or its deadline timer; one that has not read it a
// liveness TTL later (45s by default) is in a process that has stopped
// itself. An hour is far past that, and the rows are deleted after the
// last read, never before it.
const CallRetention = time.Hour

// DeferredTTL is how long a deferred order waits for its machine.
const DeferredTTL = 7 * 24 * time.Hour

// NewDeferredCall queues op for machine m whoever holds it, now or once its
// daemon connects, until DeferredTTL: an order (a stop) the caller could not
// deliver and no one waits for. Offline does not end it; the deadline, a
// revocation or the daemon's report does.
func NewDeferredCall(id CallID, m *Machine, op Op, now time.Time) (*Call, CallQueued, error) {
	c, ev, err := NewCall(id, m, Route{Kind: RouteRemote}, op, kernel.LeaseRef{}, nil, now.Add(DeferredTTL))
	if err != nil {
		return nil, CallQueued{}, err
	}
	c.durable = true
	return c, ev, nil
}

// Durable reports a deferred order.
func (c *Call) Durable() bool { return c.durable }

// Dispatch hands the op and the sealed headers to the sender exactly once
// and records the epoch it was sent under. The call keeps no sealed headers
// afterwards, and no payload unless it is durable, so a requeue can send it
// again.
func (c *Call) Dispatch(hv HolderView, now time.Time) (Op, SealedHeaders, CallDispatched, error) {
	if c.state != CallQueuedState {
		return Op{}, nil, CallDispatched{}, ErrCallClosed
	}
	if hv.Machine != c.machine {
		return Op{}, nil, CallDispatched{}, ErrWrongMachine
	}
	if hv.State != StateConnected {
		return Op{}, nil, CallDispatched{}, ErrMachineOffline
	}
	if !now.Before(c.deadline) {
		return Op{}, nil, CallDispatched{}, fmt.Errorf("%w: deadline passed", ErrCallClosed)
	}
	op, h := c.op, c.sealed
	c.sealed, c.state, c.dispEpoch, c.dispatched = nil, CallDispatchedState, hv.Epoch, true
	if !c.durable {
		c.op.Payload = nil
	}
	return op, h, CallDispatched{CallID: c.id, Epoch: hv.Epoch}, nil
}

// Report ends the call with the daemon's outcome. Any epoch at or above the
// dispatch epoch on the same machine is accepted, so a result survives a
// reconnect (D-machine-3).
func (c *Call) Report(from kernel.MachineID, epoch Epoch, r Outcome, now time.Time) (CallEnded, error) {
	if from != c.machine {
		return CallEnded{}, ErrWrongMachine
	}
	if c.state == CallEndedState {
		return CallEnded{}, ErrCallClosed
	}
	if !c.dispatched || epoch < c.dispEpoch {
		return CallEnded{}, ErrStaleEpoch
	}
	if !r.reportable() {
		return CallEnded{}, fmt.Errorf("%w: outcome kind %d", ErrInvalid, r.Kind)
	}
	return c.end(r, now), nil
}

func (c *Call) end(o Outcome, now time.Time) CallEnded {
	c.state, c.outcome, c.endedAt, c.sealed = CallEndedState, o, now, nil
	return CallEnded{CallID: c.id, Outcome: o, WasDispatched: c.dispatched}
}

// Cancel ends a Queued call at once and moves a Dispatched one to
// CancelRequested. send is true when a cancel frame must reach the
// machine's holder; the daemon's report then ends the call.
func (c *Call) Cancel(now time.Time) (ev CallCancelRequested, send bool) {
	switch c.state {
	case CallQueuedState:
		c.end(Cancelled(CancelRequested), now)
		return CallCancelRequested{CallID: c.id}, false
	case CallDispatchedState, CallCancelRequestedState:
		c.state = CallCancelRequestedState
		return CallCancelRequested{CallID: c.id, Epoch: c.dispEpoch}, true
	}
	return CallCancelRequested{}, false
}

// AbortCallerLost ends a call whose Caller lease was lost, so a taken-over
// attempt's request stops being billed (D-machine-17).
func (c *Call) AbortCallerLost(now time.Time) (CallEnded, bool) {
	if c.state == CallEndedState {
		return CallEnded{}, false
	}
	return c.end(Cancelled(CancelCallerLost), now), true
}

// Rebase fixes the daemon-seq offset of the body log. Only a Local call,
// switching from memory delivery to the log before its first chunk is
// stored, may set a non-zero base; it is set once (D-machine-app-3).
func (c *Call) Rebase(base, head kernel.Seq) error {
	if c.baseSet && c.base == base {
		return nil
	}
	if c.baseSet || (head != 0 && base != 0) {
		return ErrBaseFixed
	}
	if base != 0 && c.route != RouteLocal {
		return ErrBaseFixed
	}
	if base < 0 {
		return fmt.Errorf("%w: base %d", ErrInvalid, base)
	}
	c.base, c.baseSet = base, true
	return nil
}

// Settle ends a call the daemon can no longer report: deadline passed,
// holder offline or revoked. Dispatched calls end Lost, others Failed.
func (c *Call) Settle(hv HolderView, now time.Time) (CallEnded, bool) {
	if c.state == CallEndedState {
		return CallEnded{}, false
	}
	switch {
	case !now.Before(c.deadline):
		return c.end(TimedOut(), now), true
	case hv.State == StateRevoked:
		return c.end(c.unreachable(FailureRevoked), now), true
	case hv.State == StateOffline && c.durable:
		// It waits for the next connection; changed only when it was out.
		return CallEnded{}, c.requeue()
	case hv.State == StateOffline:
		return c.end(c.unreachable(FailureOffline), now), true
	}
	return CallEnded{}, false
}

// requeue puts a dispatched durable order back in the queue: its daemon
// may never have got it, and an order runs idempotently.
func (c *Call) requeue() bool {
	if c.state != CallDispatchedState && c.state != CallCancelRequestedState {
		return false
	}
	c.state, c.dispEpoch, c.dispatched = CallQueuedState, 0, false
	return true
}

// Forget ends a call dispatched under an epoch before epoch whose daemon,
// reconnecting at epoch, no longer has it: it may have run, so it is Lost.
// A durable order is queued again instead, for this connection to send.
func (c *Call) Forget(epoch Epoch, now time.Time) (CallEnded, bool) {
	if c.state == CallEndedState || !c.dispatched || c.dispEpoch >= epoch {
		return CallEnded{}, false
	}
	if c.durable {
		return CallEnded{}, c.requeue()
	}
	return c.end(Lost(), now), true
}

func (c *Call) unreachable(f FailureKind) Outcome {
	if c.dispatched {
		return Lost()
	}
	return Failed(f)
}

// Caller returns the httprelay caller lease; ok is false without one.
func (c *Call) Caller() (kernel.LeaseRef, bool) { return c.caller, c.caller != kernel.LeaseRef{} }

// LeaseKey is the holder lease key, taken from the call's own machine and
// never from what a connection reports (D-machine-16).
func (c *Call) LeaseKey() string { return LeaseKey(c.machine) }

// LeaseKey is the store.Lease key of a machine's holder.
func LeaseKey(id kernel.MachineID) string { return "machine/" + string(id) }

func (c *Call) ID() CallID                  { return c.id }
func (c *Call) MachineID() kernel.MachineID { return c.machine }
func (c *Call) Route() RouteKind            { return c.route }
func (c *Call) Op() Op                      { return c.op }
func (c *Call) Deadline() time.Time         { return c.deadline }
func (c *Call) State() CallState            { return c.state }
func (c *Call) Ended() bool                 { return c.state == CallEndedState }
func (c *Call) Outcome() Outcome            { return c.outcome }
func (c *Call) WasDispatched() bool         { return c.dispatched }
func (c *Call) DispatchEpoch() Epoch        { return c.dispEpoch }
func (c *Call) BaseOffset() kernel.Seq      { return c.base }
func (c *Call) BodyEnded() bool             { return c.bodyEnded }

// InMemoryBody reports whether the body may go straight to an in-process
// waiter instead of the log: a Local call, sent by the process its reader
// runs in, whose log has not begun.
func (c *Call) InMemoryBody() bool {
	return c.route == RouteLocal && !c.baseSet
}

// BodyHead is the last stored log seq of the body, 0 before the first.
func (c *Call) BodyHead() kernel.Seq { return c.bodyHead }
