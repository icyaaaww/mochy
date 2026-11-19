package kernel

import "time"

// Clock is the application clock: business timestamps and business deadlines
// come from it. Lease expiry and mechanism rhythm (renewal, flushing,
// heartbeats, I/O timeouts) never go through it. It is injected only through
// constructor parameters.
type Clock interface {
	// Now returns the current application time. Of two calls ordered by
	// happens-before on one instance, the later is never earlier.
	Now() time.Time
	// NewTimer fires once on C() after Now() has advanced by at least d;
	// d <= 0 fires immediately. The wall provider counts awake time only, so a
	// consumer waiting on a persisted wall deadline must bound each wait and
	// re-check Now() on waking.
	NewTimer(d time.Duration) Timer
}

// Timer is a one-shot timer without Reset; make a new one to time again.
type Timer interface {
	// C delivers at most one value, never earlier than Now()+d at creation.
	C() <-chan time.Time
	// Stop returns true while the value has not been received (including a
	// due but unread value), after which C delivers nothing. It returns false
	// once the value was received or the timer was stopped. It is safe to call
	// concurrently and repeatedly.
	Stop() bool
}
