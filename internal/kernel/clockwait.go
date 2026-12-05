package kernel

import (
	"context"
	"time"
)

// ClockTimeout is ctx cancelled once d has passed on clock, so a business
// budget moves with the clock a test advances by hand; d <= 0 cancels at
// once.
func ClockTimeout(ctx context.Context, clock Clock, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	t := clock.NewTimer(max(d, 0))
	go func() {
		defer t.Stop()
		select {
		case <-t.C():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// Pause waits d on clock, or less when ctx ends first; it returns
// ctx.Err() when ctx ended first, else nil.
func Pause(ctx context.Context, clock Clock, d time.Duration) error {
	t := clock.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C():
		return nil
	}
}

// CancelOnClose cancels ctx with cause once ch closes. The returned func
// stops watching; the watch also ends with ctx.
func CancelOnClose(ctx context.Context, cancel context.CancelCauseFunc, ch <-chan struct{}, cause error) (stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-ch:
			cancel(cause)
		case <-ctx.Done():
		case <-done:
		}
	}()
	return func() { close(done) }
}
