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

// beginFirstFrameTimers starts the slow-TTFT and hard first-frame timeout
// timers for a streaming attempt's begin phase. For aggregate channels, outer
// slow-TTFT and hard-timeout durations anchor to c.inner.Started so a fallback
// into an aggregate channel starts with a fresh pass budget while capping
// total time across inner sources. Stopping waits for the watcher goroutine so
// no notice or cancellation can race with the first output token.
func (a *attempt) beginFirstFrameTimers() func() {
	var (
		elapsed           time.Duration
		notified          bool
		attemptFirstFrame = a.c.Policy.FirstFrameTimeout
	)
	if in := a.c.inner; in != nil {
		elapsed = max(a.c.r.opts.clock.Now().Sub(in.Started), 0)
		attemptFirstFrame = in.Policy.FirstFrameTimeout
		a.c.mu.Lock()
		notified = a.c.slowNotified
		a.c.mu.Unlock()
	}

	b := outerFirstFrameBudget(a.public.Policy, elapsed, notified)
	if b.hardExpired {
		a.cancel(errFirstFrameTimeout)
		return func() {}
	}
	var (
		slowDur   time.Duration
		hardDur   time.Duration
		hardCause error
	)
	if b.hardLeft > 0 {
		hardDur, hardCause = b.hardLeft, errFirstFrameTimeout
	}
	if attemptFirstFrame > 0 && (hardDur == 0 || attemptFirstFrame < hardDur) {
		hardDur, hardCause = attemptFirstFrame, errResponseTimeout
	}
	if b.slowExpired {
		if a.onSlowTTFT() {
			return func() {}
		}
	} else if b.slowLeft > 0 && (hardDur == 0 || b.slowLeft < hardDur) {
		slowDur = b.slowLeft
	}
	if slowDur == 0 && hardDur == 0 {
		return func() {}
	}

	var slowTimer, hardTimer kernel.Timer
	var slowCh, hardCh <-chan time.Time
	if slowDur > 0 {
		slowTimer = a.c.r.opts.clock.NewTimer(slowDur)
		slowCh = slowTimer.C()
	}
	if hardDur > 0 {
		hardTimer = a.c.r.opts.clock.NewTimer(hardDur)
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
				a.cancel(hardCause)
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

// triggerSlowTTFT handles a slow-TTFT threshold crossing for pub: in automatic
// mode with another unspent candidate, it marks slowNotified and returns true
// so the caller aborts the pass with errSlowTTFT; otherwise it marks
// slowNotified, emits RetrySlowTTFT outside c.mu, and returns false.
func (c *call) triggerSlowTTFT(pub domain.Candidate) (autoSwitch bool) {
	c.mu.Lock()
	auto := pub.Policy.SlowTTFTAuto && !c.Manual && domain.NextFrom(c.Candidates, c.At, c.Spent) >= 0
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

// beginTimeoutError resolves a tie when an aggregate's inner MaxElapsed
// expires at the same instant as the outer first-frame redline or auto-switch
// slow-TTFT threshold during streaming begin. Caller must have stopped the
// beginFirstFrameTimers goroutine first.
func (a *attempt) beginTimeoutError(err error) error {
	if err != errSourceTimeout || a.c.inner == nil {
		return err
	}
	elapsed := max(a.c.r.opts.clock.Now().Sub(a.c.inner.Started), 0)
	a.c.mu.Lock()
	notified := a.c.slowNotified
	a.c.mu.Unlock()
	b := outerFirstFrameBudget(a.public.Policy, elapsed, notified)
	if b.hardExpired {
		return errFirstFrameTimeout
	}
	if a.slowSwitched {
		return errSlowTTFT
	}
	if b.slowExpired && a.onSlowTTFT() {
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
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if a.watched != nil {
		switch cause := context.Cause(a.watched); cause {
		case errSlowTTFT, errFirstFrameTimeout, errResponseTimeout, errSourceTimeout, errRouteTimeout:
			return cause
		}
	}
	return err
}
