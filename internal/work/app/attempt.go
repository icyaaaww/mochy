package app

import (
	"context"
	"errors"
	"runtime/debug"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/work/domain"
)

// RunAttempt runs one claimed attempt on the held ctx its claim's Hold
// returned. There is no heartbeat (D-r2-1): the store's liveness row says
// this process is alive. It cancels the handler's ctx with a typed cause:
// ErrTimedOut past Deadline (none when it is zero), ErrDraining
// when Drain's grace runs out, store.ErrProcessStopped when the process
// stops itself. Past Deadline+TimeoutGrace it ends the attempt itself. On
// a self-stop or a forced drain it never calls End: the attempt is over for
// this process as after a crash and the next holder takes it over. It
// returns only after the handler returns; a forced attempt hands its slot
// back to Drain at once.
type RunAttempt struct {
	Items   Items
	Clock   kernel.Clock
	Process *Process
}

func (u RunAttempt) Do(held context.Context, in AttemptInput, reg KindReg) {
	actx, cancel := context.WithCancelCause(held)
	defer cancel(context.Canceled)
	s, ok := u.Process.register(in.ItemID, in.Lease, cancel)
	if !ok {
		u.end(held, in, reg.Spec, domain.Outcome{Kind: domain.OutcomeYielded})
		return
	}
	defer u.Process.unregister(in.ItemID, s)
	defer s.end()
	in.Yield = u.Process.yield
	// The deadline is armed before the handler starts. Now() and NewTimer
	// read the clock twice, and the timer fires late by however far the
	// clock moved between them: a clock moved past Deadline in that gap
	// would leave the attempt running a whole timeout more. Armed first, it
	// is already pending when anything the handler does moves the clock.
	var deadline <-chan time.Time
	if !in.Deadline.IsZero() {
		t := u.Clock.NewTimer(in.Deadline.Sub(u.Clock.Now()))
		defer t.Stop()
		deadline = t.C()
	}
	result := make(chan domain.Outcome, 1)
	go func() { result <- u.handle(actx, reg.Handler, in) }()
	u.supervise(held, cancel, in, reg.Spec, s, deadline, result)
}

func (u RunAttempt) supervise(held context.Context, cancel context.CancelCauseFunc, in AttemptInput, spec domain.KindSpec, s *slot,
	deadline <-chan time.Time, result <-chan domain.Outcome) {
	o := u.Process.opts
	var grace <-chan time.Time
	timeout := func() {
		if grace == nil {
			cancel(ErrTimedOut)
			grace = time.After(o.TimeoutGrace)
		}
	}
	// closeOut ends the attempt early (or not at all), then waits for the
	// handler before the slot is returned.
	closeOut := func(out *domain.Outcome) {
		if out != nil {
			u.end(held, in, spec, *out)
		}
		s.end()
		<-result
	}
	stopped := held.Done()
	for {
		select {
		case out := <-result:
			if errors.Is(context.Cause(held), store.ErrProcessStopped) || out.Recorded {
				return
			}
			u.end(held, in, spec, out)
			return
		case <-stopped:
			if errors.Is(context.Cause(held), store.ErrProcessStopped) {
				cancel(store.ErrProcessStopped)
				closeOut(nil)
				return
			}
			stopped = nil
		case <-deadline:
			timeout()
		case <-grace:
			closeOut(&domain.Outcome{Kind: domain.OutcomeTimedOut})
			return
		case <-s.force:
			s.end()
			cancel(ErrDraining)
			closeOut(nil)
			return
		}
	}
}

// end records out once, on a ctx detached from shutdown and bounded by
// EndTimeout. An outcome the domain rejects is a handler bug: it ends the
// attempt as a non-retryable failure instead of leaving it to a takeover.
func (u RunAttempt) end(ctx context.Context, in AttemptInput, spec domain.KindSpec, out domain.Outcome) {
	log := u.Process.opts.Logger
	if err := domain.ValidateOutcome(out); err != nil {
		log.Error("work: handler returned an invalid outcome", "item", in.ItemID, "kind", in.Kind, "err", err)
		out = domain.Outcome{Kind: domain.OutcomeFailed, Class: "invalid_outcome"}
	}
	ectx, cancel := context.WithTimeout(context.WithoutCancel(ctx), u.Process.opts.EndTimeout)
	defer cancel()
	_, err := u.Items.End(ectx, in.No, in.Lease, out, u.Clock.Now(), spec)
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrStaleAttempt), errors.Is(err, ErrLeaseLost),
		errors.Is(err, domain.ErrTerminal), errors.Is(err, store.ErrLeaseHeld):
		log.Info("work: attempt already superseded", "item", in.ItemID, "no", in.No, "err", err)
	default:
		log.Warn("work: end failed; the key is let go at the next renewal", "item", in.ItemID, "no", in.No, "err", err)
	}
}

// handle runs the handler; a panic is a non-retryable failure, class panic.
func (u RunAttempt) handle(ctx context.Context, h Handler, in AttemptInput) (out domain.Outcome) {
	defer func() {
		if r := recover(); r != nil {
			u.Process.opts.Logger.Error("work: handler panic", "item", in.ItemID, "kind", in.Kind, "panic", r, "stack", string(debug.Stack()))
			out = domain.Outcome{Kind: domain.OutcomeFailed, Class: "panic"}
		}
	}()
	return h.Handle(ctx, in)
}
