package app

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

var (
	errResponseTimeout   = errors.New("model response timed out")
	errSlowTTFT          = errors.New("model first token was slow")
	errFirstFrameTimeout = errors.New("model first token timed out")
)

// imageTimeFloor is the least time a positive first-frame limit grants an
// image-output call; zero stays no limit. Such a call is one paid request
// that renders for minutes before it returns anything, so a slow first
// token says nothing about the channel either: it gets no slow-TTFT notice
// or switch. routingTiming and retryTiming apply this where an attempt's
// timers are armed.
const imageTimeFloor = 180 * time.Second

func (c *call) routingTiming(p domain.RoutingPolicy) domain.RoutingPolicy {
	if c.caps.OutputsImage() {
		p.SlowTTFT, p.SlowTTFTAuto = 0, false
		p.FirstFrameTimeout = imageLimit(p.FirstFrameTimeout)
	}
	return p
}

func (c *call) retryTiming(p domain.RetryPolicy) domain.RetryPolicy {
	if c.caps.OutputsImage() {
		p.FirstFrameTimeout = imageLimit(p.FirstFrameTimeout)
	}
	return p
}

func imageLimit(d time.Duration) time.Duration {
	if d > 0 {
		return max(d, imageTimeFloor)
	}
	return d
}

// requestLimits are the per-request limits an attempt runs under: the
// aggregate source chain's inside one, else the call's.
func (c *call) requestLimits() domain.RetryPolicy {
	if c.inner != nil {
		return c.retryTiming(c.inner.Policy)
	}
	return c.retryTiming(c.Policy)
}

func (a *attempt) watchResponse(ctx context.Context) {
	watched, end := a.c.skip.watch(ctx, a.public.Key)
	p, pub := a.c.requestLimits(), a.c.routingTiming(a.public.Policy)
	if p.FirstFrameTimeout == 0 && p.IdleTimeout == 0 && pub.SlowTTFT == 0 && pub.FirstFrameTimeout == 0 {
		a.watched, a.end = watched, end
		return
	}
	watched, a.cancel = context.WithCancelCause(watched)
	a.watched = watched
	a.end = func() bool { skip := end(); a.cancel(nil); return skip }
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
// first-frame timeout timers for a streaming attempt's begin phase or a
// non-streamed image-output reply; both run until the first output token.
// For aggregate channels, outer slow-TTFT and hard-timeout durations anchor
// to c.innerStarted so a fallback into an aggregate channel starts with a
// fresh pass budget while capping total time across inner sources. Stopping
// waits for the watcher goroutine so no notice or cancellation can race with
// the first output token. The stop is idempotent: one registered with
// untilResult also runs where it was armed.
func (a *attempt) beginFirstFrameTimers() func() {
	var (
		elapsed  time.Duration
		notified bool
	)
	if a.c.inner != nil {
		a.c.mu.Lock()
		started := a.c.innerStarted
		notified = a.c.slowNotified
		a.c.mu.Unlock()
		elapsed = max(a.c.r.opts.clock.Now().Sub(started), 0)
	}

	b := outerFirstFrameBudget(a.c.routingTiming(a.public.Policy), elapsed, notified)
	if b.hardExpired {
		a.cancelTimeout(errFirstFrameTimeout)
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
				a.cancelTimeout(errFirstFrameTimeout)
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
	return sync.OnceFunc(func() {
		close(stop)
		if slowTimer != nil {
			slowTimer.Stop()
		}
		if hardTimer != nil {
			hardTimer.Stop()
		}
		<-done
	})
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

// beginTimeoutError resolves a tie when a per-request response timeout expires
// at the same instant as the routing policy's first-frame redline or
// auto-switch slow-TTFT threshold, wherever beginFirstFrameTimers runs.
// Caller must have stopped both responseTimer and beginFirstFrameTimers
// first.
func (a *attempt) beginTimeoutError(err error) error {
	if err != errResponseTimeout {
		return err
	}
	anchor := a.startedAt
	var notified bool
	if a.c.inner != nil {
		a.c.mu.Lock()
		anchor, notified = a.c.innerStarted, a.c.slowNotified
		a.c.mu.Unlock()
	}
	elapsed := max(a.c.r.opts.clock.Now().Sub(anchor), 0)
	b := outerFirstFrameBudget(a.c.routingTiming(a.public.Policy), elapsed, notified)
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
// anchored to c.innerStarted.
func (c *call) waitInnerStreaming(ctx context.Context, pub domain.Candidate, delay time.Duration) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	c.mu.Lock()
	started, notified := c.innerStarted, c.slowNotified
	c.mu.Unlock()
	elapsed := max(c.r.opts.clock.Now().Sub(started), 0)
	policy := c.routingTiming(pub.Policy)
	b := outerFirstFrameBudget(policy, elapsed, notified)
	fireSlow := func() error {
		if c.triggerSlowTTFT(pub) {
			return errSlowTTFT
		}
		if c.skip.take(pub.Key) {
			return errSkipped
		}
		return nil
	}

	if b.hardExpired {
		return errFirstFrameTimeout
	}
	waitDur := delay
	var waitCause error
	if b.hardLeft > 0 && b.hardLeft <= waitDur {
		waitDur, waitCause = b.hardLeft, errFirstFrameTimeout
	}

	var slowTimer kernel.Timer
	var slowCh <-chan time.Time
	switch {
	case b.slowExpired:
		if err := fireSlow(); err != nil {
			return err
		}
	case b.slowLeft > 0 && (b.slowLeft < waitDur || (waitCause == nil && b.slowLeft <= waitDur)):
		slowTimer = c.r.opts.clock.NewTimer(b.slowLeft)
		defer slowTimer.Stop()
		slowCh = slowTimer.C()
	}
	if waitDur <= 0 {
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
			if waitCause == nil && slowCh != nil {
				if policy.SlowTTFT-max(c.r.opts.clock.Now().Sub(started), 0) <= 0 {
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
	p := a.c.requestLimits()
	d := p.FirstFrameTimeout
	if idle {
		d = p.IdleTimeout
	}
	if d == 0 {
		return func() {}
	}
	return a.timer(d, errResponseTimeout)
}

// timer's stop is idempotent: one registered with untilResult also runs
// where it was armed.
func (a *attempt) timer(d time.Duration, cause error) func() {
	timer := a.c.r.opts.clock.NewTimer(d)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-stop:
		case <-timer.C():
			a.cancelTimeout(cause)
		}
	}()
	return sync.OnceFunc(func() { close(stop); timer.Stop(); <-done })
}

// cancelTimeout binds the observation's timeout cause before cancelling
// a.watched so relay paths only run timeout attribution when this attempt
// timer won the cancellation.
func (a *attempt) cancelTimeout(cause error) {
	a.timeoutOnce.Do(func() {
		a.obs.SetTimeoutCause(cause)
		a.cancel(cause)
	})
}

// untilResult registers the stop of a timer that bounds an image-output call
// only until its paid result is in hand (resultInHand). Other calls stop
// their timers only where they were armed.
func (a *attempt) untilResult(stop func()) {
	if !a.c.caps.OutputsImage() {
		return
	}
	a.resultMu.Lock()
	a.resultTimers = append(a.resultTimers, stop)
	a.resultMu.Unlock()
}

// resultInHand stops the timers registered with untilResult: the reply was
// read in full and the result is paid for, so failing it over or cutting it
// off would only lose it. Downloading its image URLs is bounded by the
// download's own timeout and a stop. Later calls do nothing.
func (a *attempt) resultInHand() {
	a.resultMu.Lock()
	stops := a.resultTimers
	a.resultTimers = nil
	a.resultMu.Unlock()
	for _, stop := range stops {
		stop()
	}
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
		case errSlowTTFT, errFirstFrameTimeout, errResponseTimeout:
			return cause
		}
	}
	return nil
}
