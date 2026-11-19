package app

import (
	"context"
	"errors"
	"time"
)

var (
	errRouteTimeout    = errors.New("channel routing time budget exhausted")
	errSourceTimeout   = errors.New("source routing time budget exhausted")
	errResponseTimeout = errors.New("model response timed out")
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
	if cause == nil && p.FirstFrameTimeout == 0 && p.IdleTimeout == 0 {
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
func (a *attempt) responseError(err error) error {
	if a.watched != nil {
		cause := context.Cause(a.watched)
		if cause == errResponseTimeout || cause == errSourceTimeout || cause == errRouteTimeout {
			return cause
		}
	}
	return err
}
