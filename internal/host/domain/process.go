package domain

import (
	"fmt"
	"time"
)

// State is the Process lifecycle state. It only moves forward.
type State string

const (
	StateBooting  State = "booting"
	StateServing  State = "serving"
	StateDraining State = "draining"
	StateStopped  State = "stopped"
)

// StopReason says why the process stopped.
type StopReason string

const (
	StopDrained    StopReason = "drained"
	StopDeadline   StopReason = "deadline"
	StopBootFailed StopReason = "boot-failed"
)

// Process is the in-memory lifecycle of this one process. It is never
// persisted, and a replay stack is not a Process.
type Process struct {
	state    State
	plan     DeploymentPlan
	booted   bool
	deadline time.Time
	reason   StopReason
}

// NewProcess starts in Booting.
func NewProcess() *Process { return &Process{state: StateBooting} }

func (p *Process) State() State { return p.state }

// Ready is true only while Serving.
func (p *Process) Ready() bool { return p.state == StateServing }

// Deadline is the drain deadline fixed by BeginDrain; zero before it.
func (p *Process) Deadline() time.Time { return p.deadline }

// Reason is set once Stopped.
func (p *Process) Reason() StopReason { return p.reason }

// Plan is the plan Boot accepted.
func (p *Process) Plan() DeploymentPlan { return p.plan }

// Timings are the booted plan's, or DefaultTimings before a plan was
// accepted (a drain during or after a failed Plan).
func (p *Process) Timings() Timings {
	if !p.booted {
		return DefaultTimings()
	}
	return p.plan.Timings()
}

// Boot records plan, which must come from Plan. It is accepted once, in
// Booting; opening the store and assembling are the use case's work.
func (p *Process) Boot(plan DeploymentPlan) error {
	if p.state != StateBooting || p.booted {
		return p.invalid("boot")
	}
	if !plan.Built() {
		return ErrPlanNotBuilt
	}
	p.plan, p.booted = plan, true
	return nil
}

// MarkServing moves a booted process from Booting to Serving.
func (p *Process) MarkServing() error {
	if p.state != StateBooting || !p.booted {
		return p.invalid("serve")
	}
	p.state = StateServing
	return nil
}

// BeginDrain moves Serving or Booting to Draining with the deadline the
// caller computed. Repeating it while Draining changes nothing.
func (p *Process) BeginDrain(deadline time.Time) error {
	switch p.state {
	case StateDraining:
		return nil
	case StateServing, StateBooting:
		p.state, p.deadline = StateDraining, deadline
		return nil
	}
	return p.invalid("drain")
}

// MarkStopped ends the process. From Booting the only reason is
// boot-failed; from Draining it is drained or deadline.
func (p *Process) MarkStopped(reason StopReason) error {
	ok := false
	switch p.state {
	case StateBooting:
		ok = reason == StopBootFailed
	case StateDraining:
		ok = reason == StopDrained || reason == StopDeadline
	}
	if !ok {
		return p.invalid("stop " + string(reason))
	}
	p.state, p.reason = StateStopped, reason
	return nil
}

func (p *Process) invalid(op string) error {
	return fmt.Errorf("%w: %s from %s", ErrInvalidTransition, op, p.state)
}
