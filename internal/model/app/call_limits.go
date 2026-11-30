package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

var (
	errRouteTimeout      = errors.New("channel routing time budget exhausted")
	errSourceTimeout     = errors.New("source routing time budget exhausted")
	errResponseTimeout   = errors.New("model response timed out")
	errSlowTTFT          = errors.New("model first token was slow")
	errFirstFrameTimeout = errors.New("model first token timed out")
)

// remaining picks the earliest active layer deadline. A retry starts a fresh
// source chain only when the outer layer has granted a new attempt.
func (c *call) remaining() (time.Duration, error) {
	if c.Policy.MaxElapsed == 0 && (c.inner == nil || c.inner.Policy.MaxElapsed == 0) {
		return 0, nil
	}
	now := c.r.opts.clock.Now()
	var d time.Duration
	var cause error
	if c.Policy.MaxElapsed > 0 {
		d = c.Policy.MaxElapsed - now.Sub(c.Started)
		cause = errRouteTimeout
		if d <= 0 {
			return d, cause
		}
	}
	if in := c.inner; in != nil && in.Policy.MaxElapsed > 0 {
		left := in.Policy.MaxElapsed - now.Sub(in.Started)
		if cause == nil || left < d {
			d = left
			cause = errSourceTimeout
		}
	}
	return d, cause
}

func (a *attempt) watchResponse(ctx context.Context) {
	watched, end := a.c.skip.watch(ctx, a.public.Key)
	left, cause := a.c.remaining()
	p := a.c.Policy
	if a.c.inner != nil {
		p = a.c.inner.Policy
	}
	if cause == nil && p.FirstFrameTimeout == 0 && p.IdleTimeout == 0 &&
		a.public.Policy.SlowTTFT == 0 && a.public.Policy.FirstFrameTimeout == 0 {
		a.watched, a.end = watched, end
		return
	}
	watched, a.cancel = context.WithCancelCause(watched)
	cancelBudget := func() {}
	if cause != nil {
		if left <= 0 {
			a.cancel(cause)
		} else {
			cancelBudget = a.timer(left, cause)
		}
	}
	a.watched = watched
	a.end = func() bool { skip := end(); cancelBudget(); a.cancel(nil); return skip }
}

type firstFrameBudget struct {
	hardLeft    time.Duration
	hardExpired bool
	slowLeft    time.Duration
	slowExpired bool
}

func outerFirstFrameBudget(policy domain.RoutingPolicy, elapsed time.Duration, notified bool) firstFrameBudget {
	var b firstFrameBudget
	if policy.FirstFrameTimeout > 0 {
		if left := policy.FirstFrameTimeout - elapsed; left <= 0 {
			b.hardExpired = true
		} else {
			b.hardLeft = left
		}
	}
	if !notified && policy.SlowTTFT > 0 {
		if left := policy.SlowTTFT - elapsed; left <= 0 {
			b.slowExpired = true
		} else {
			b.slowLeft = left
		}
	}
	return b
}

// beginFirstFrameTimers starts the routing policy's slow-TTFT and hard
// first-frame timeout timers for a streaming attempt's begin phase; both run
// until the first output token. For aggregate channels, outer slow-TTFT and
// hard-timeout durations anchor to c.inner.Started so a fallback into an
// aggregate channel starts with a fresh pass budget while capping total time
// across inner sources. Stopping waits for the watcher goroutine so no notice
// or cancellation can race with the first output token.
func (a *attempt) beginFirstFrameTimers() func() {
	var (
		elapsed  time.Duration
		notified bool
	)
	if in := a.c.inner; in != nil {
		elapsed = max(a.c.r.opts.clock.Now().Sub(in.Started), 0)
		a.c.mu.Lock()
		notified = a.c.slowNotified
		a.c.mu.Unlock()
	}

	b := outerFirstFrameBudget(a.public.Policy, elapsed, notified)
	if b.hardExpired {
		a.cancel(errFirstFrameTimeout)
		return func() {}
	}
	var slowDur time.Duration
	if b.slowExpired {
		if a.onSlowTTFT() {
			return func() {}
		}
	} else if b.slowLeft > 0 && (b.hardLeft == 0 || b.slowLeft < b.hardLeft) {
		slowDur = b.slowLeft
	}
	if slowDur == 0 && b.hardLeft == 0 {
		return func() {}
	}

	var slowTimer, hardTimer kernel.Timer
	var slowCh, hardCh <-chan time.Time
	if slowDur > 0 {
		slowTimer = a.c.r.opts.clock.NewTimer(slowDur)
		slowCh = slowTimer.C()
	}
	if b.hardLeft > 0 {
		hardTimer = a.c.r.opts.clock.NewTimer(b.hardLeft)
		hardCh = hardTimer.C()
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			case <-hardCh:
				select {
				case <-stop:
					return
				default:
				}
				a.cancel(errFirstFrameTimeout)
				return
			case <-slowCh:
				slowCh = nil
				select {
				case <-stop:
					return
				default:
				}
				if a.onSlowTTFT() || hardCh == nil {
					return
				}
			}
		}
	}()
	return func() {
		close(stop)
		if slowTimer != nil {
			slowTimer.Stop()
		}
		if hardTimer != nil {
			hardTimer.Stop()
		}
		<-done
	}
}

func (c *call) canAutoSlowTTFTLocked(pub domain.Candidate) bool {
	return pub.Policy.SlowTTFTAuto && !c.Manual && domain.NextFrom(c.Candidates, c.At, c.Spent) >= 0
}

// claimAutoSlowTTFT reports whether an automatic slow-TTFT switch applies to
// pub without emitting a manual RetrySlowTTFT notice.
func (c *call) claimAutoSlowTTFT(pub domain.Candidate) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.canAutoSlowTTFTLocked(pub) {
		return false
	}
	if c.inner != nil {
		c.slowNotified = true
	}
	return true
}

// triggerSlowTTFT handles a slow-TTFT threshold crossing for pub: in automatic
// mode with another unspent candidate, it marks slowNotified and returns true
// so the caller aborts the pass with errSlowTTFT; otherwise it marks
// slowNotified, emits RetrySlowTTFT outside c.mu, and returns false.
func (c *call) triggerSlowTTFT(pub domain.Candidate) (autoSwitch bool) {
	c.mu.Lock()
	auto := c.canAutoSlowTTFTLocked(pub)
	switchable := c.switchableLocked()
	if c.inner != nil {
		c.slowNotified = true
	}
	c.mu.Unlock()
	if auto {
		return true
	}
	c.notifyRetry(Retry{
		Reason:     RetrySlowTTFT,
		Channel:    pub.Ref(),
		Switchable: switchable,
		Delay:      pub.Policy.SlowTTFT,
	})
	return false
}

// onSlowTTFT reacts when the slow-TTFT threshold elapses without a substantial
// output token: in automatic mode with another unspent candidate, it cancels
// the attempt with errSlowTTFT; otherwise it emits RetrySlowTTFT outside c.mu.
func (a *attempt) onSlowTTFT() (switched bool) {
	if a.c.triggerSlowTTFT(a.public) {
		a.slowSwitched = true
		a.cancel(errSlowTTFT)
		return true
	}
	return false
}

// beginTimeoutError resolves a tie when a per-request response timeout or an
// aggregate's inner MaxElapsed expires at the same instant as the routing
// policy's first-frame redline or auto-switch slow-TTFT threshold during
// streaming begin. Caller must have stopped both responseTimer and
// beginFirstFrameTimers first.
func (a *attempt) beginTimeoutError(err error) error {
	if err != errResponseTimeout && (err != errSourceTimeout || a.c.inner == nil) {
		return err
	}
	anchor := a.startedAt
	var notified bool
	if in := a.c.inner; in != nil {
		anchor = in.Started
		a.c.mu.Lock()
		notified = a.c.slowNotified
		a.c.mu.Unlock()
	}
	elapsed := max(a.c.r.opts.clock.Now().Sub(anchor), 0)
	b := outerFirstFrameBudget(a.public.Policy, elapsed, notified)
	if b.hardExpired {
		return errFirstFrameTimeout
	}
	if a.slowSwitched {
		return errSlowTTFT
	}
	if b.slowExpired && a.c.claimAutoSlowTTFT(a.public) {
		a.slowSwitched = true
		return errSlowTTFT
	}
	return err
}

// waitInnerStreaming waits out an aggregate inner retry backoff (or checks
// outer streaming deadlines before an inner source switch) while enforcing the
// outer public channel's FirstFrameTimeout redline and SlowTTFT threshold
// anchored to in.Started.
func (c *call) waitInnerStreaming(ctx context.Context, pub domain.Candidate, in *domain.RouteCursor, delay time.Duration) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	elapsed := max(c.r.opts.clock.Now().Sub(in.Started), 0)
	c.mu.Lock()
	notified := c.slowNotified
	c.mu.Unlock()
	b := outerFirstFrameBudget(pub.Policy, elapsed, notified)
	fireSlow := func() error {
		if c.triggerSlowTTFT(pub) {
			return errSlowTTFT
		}
		if c.skip.take(pub.Key) {
			return errSkipped
		}
		return nil
	}

	waitDur := delay
	var waitCause error
	if left, cause := c.remaining(); cause != nil && left <= waitDur {
		waitDur, waitCause = left, cause
	}
	if b.hardExpired {
		if waitCause == errRouteTimeout && waitDur <= 0 {
			return errRouteTimeout
		}
		return errFirstFrameTimeout
	}
	if b.hardLeft > 0 && (b.hardLeft < waitDur || (waitCause != errRouteTimeout && b.hardLeft <= waitDur)) {
		waitDur, waitCause = b.hardLeft, errFirstFrameTimeout
	}
	if waitCause != nil && waitDur <= 0 {
		if waitCause == errSourceTimeout && b.slowExpired {
			if err := fireSlow(); err != nil {
				return err
			}
		}
		return waitCause
	}

	var slowTimer kernel.Timer
	var slowCh <-chan time.Time
	switch {
	case b.slowExpired:
		if err := fireSlow(); err != nil {
			return err
		}
	case b.slowLeft > 0 && (b.slowLeft < waitDur || ((waitCause == nil || waitCause == errSourceTimeout) && b.slowLeft <= waitDur)):
		slowTimer = c.r.opts.clock.NewTimer(b.slowLeft)
		defer slowTimer.Stop()
		slowCh = slowTimer.C()
	}
	if waitDur <= 0 && waitCause == nil {
		if c.skip.take(pub.Key) {
			return errSkipped
		}
		return nil
	}

	t := c.r.opts.clock.NewTimer(waitDur)
	defer t.Stop()
	for {
		select {
		case <-t.C():
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if (waitCause == nil || waitCause == errSourceTimeout) && slowCh != nil {
				if pub.Policy.SlowTTFT-max(c.r.opts.clock.Now().Sub(in.Started), 0) <= 0 {
					if err := fireSlow(); err != nil {
						return err
					}
				}
			}
			return waitCause
		case <-slowCh:
			slowCh = nil
			if ctx.Err() != nil {
				return context.Cause(ctx)
			}
			if err := fireSlow(); err != nil {
				return err
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-c.skip.ch:
			if c.skip.applies(pub.Key) {
				return errSkipped
			}
		}
	}
}

// A timer belongs to one outstanding receive. Stop synchronizes with a
// firing callback so it cannot cancel the next receive.
func (a *attempt) responseTimer(idle bool) func() {
	policy := a.c.Policy
	if a.c.inner != nil {
		policy = a.c.inner.Policy
	}
	d := policy.FirstFrameTimeout
	if idle {
		d = policy.IdleTimeout
	}
	if d == 0 {
		return func() {}
	}
	return a.timer(d, errResponseTimeout)
}

func (a *attempt) timer(d time.Duration, cause error) func() {
	timer := a.c.r.opts.clock.NewTimer(d)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-stop:
		case <-timer.C():
			a.cancel(cause)
		}
	}()
	return func() { close(stop); timer.Stop(); <-done }
}

func isAttemptTimeout(err error) bool {
	return errors.Is(err, errResponseTimeout) || errors.Is(err, errSlowTTFT) || errors.Is(err, errFirstFrameTimeout)
}

func (a *attempt) responseError(ctx context.Context, err error) error {
	if cause := a.endedBy(ctx); cause != nil {
		return cause
	}
	return err
}

// endedBy is the reason the call was ended from outside, a cancel or one
// of the attempt's own limits, or nil while it was not.
func (a *attempt) endedBy(ctx context.Context) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if a.watched != nil {
		switch cause := context.Cause(a.watched); cause {
		case errSlowTTFT, errFirstFrameTimeout, errResponseTimeout, errSourceTimeout, errRouteTimeout:
			return cause
		}
	}
	return nil
}
