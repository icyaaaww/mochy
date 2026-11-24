package domain

import (
	"fmt"
	"time"
)

// Timings are the liveness and drain durations an operator sets (D-test-4).
// The store renews the process's liveness row every LivenessTTL/3, so the
// renew interval is always below the TTL and is not configured on its own.
type Timings struct {
	// LivenessTTL is the TTL of this process's liveness row (D-r2-12): a
	// crashed process's keys are taken over once it lapses, and the process
	// stops itself after 2/3 of it of failed renewals.
	LivenessTTL time.Duration
	// DrainGrace bounds a drain; past it the cost is only reader
	// reconnects and attempts taken over, no facts are lost.
	DrainGrace time.Duration
	// DrainProbeDelay opens the grace: still serving, not ready, so the
	// load balancer sees not-ready before connections go.
	DrainProbeDelay time.Duration
	// AskAway is how long a question waits for a user nobody sees watching
	// before they start answering; zero is the default.
	AskAway time.Duration
	// AskEngaged is that wait once the user has started answering; zero
	// is the inbox's 30-minute default.
	AskEngaged time.Duration
}

// MinLivenessTTL keeps the TTL/3 renew interval well above a store round
// trip.
const MinLivenessTTL = time.Second

// DefaultTimings are the server binary's values when none are given.
// LivenessTTL is the old system's 45s work lease, so a crash is taken over
// as late as before (D-r2-12); DrainGrace is the old
// server.shutdown_budget default (910e189 internal/conf/conf.go:227).
func DefaultTimings() Timings {
	return Timings{LivenessTTL: 45 * time.Second, DrainGrace: 20 * time.Second, DrainProbeDelay: 5 * time.Second}
}

// DesktopTimings are the desktop binary's values when none are given:
// DefaultTimings without the probe delay. Nothing probes the desktop, so
// its quit does not wait for a load balancer to see it not ready.
func DesktopTimings() Timings {
	t := DefaultTimings()
	t.DrainProbeDelay = 0
	return t
}

// FitProbeDelay drops a default probe delay the grace is too short to hold:
// the old shutdown budget took any positive length, and the not-ready wait
// only opens it. A delay the operator set is left for Validate to judge.
func (t Timings) FitProbeDelay(set bool) Timings {
	if !set && t.DrainProbeDelay >= t.DrainGrace {
		t.DrainProbeDelay = 0
	}
	return t
}

// WriteTimeout bounds a write that must land after its caller's ctx ended:
// the end of an attempt, the record of a stop. It is the old dbWriteTimeout
// (910e189 internal/service/chat.go:939), which was not configurable.
const WriteTimeout = 30 * time.Second

// DefaultAskAway is the away timeout of a question, as the old
// AskUserQuestion had it.
const DefaultAskAway = 30 * time.Second

// AskAwayOrDefault is AskAway, or DefaultAskAway when it is unset.
func (t Timings) AskAwayOrDefault() time.Duration {
	if t.AskAway == 0 {
		return DefaultAskAway
	}
	return t.AskAway
}

// Validate returns ErrInvalidConfig unless the liveness TTL is at least
// MinLivenessTTL, the probe delay lies inside a positive grace and the ask
// away timeout is not negative.
func (t Timings) Validate() error {
	switch {
	case t.LivenessTTL < MinLivenessTTL:
		return fmt.Errorf("%w: liveness ttl %v is below %v", ErrInvalidConfig, t.LivenessTTL, MinLivenessTTL)
	case t.DrainGrace <= 0:
		return fmt.Errorf("%w: drain grace %v is not positive", ErrInvalidConfig, t.DrainGrace)
	case t.DrainProbeDelay < 0 || t.DrainProbeDelay >= t.DrainGrace:
		return fmt.Errorf("%w: drain probe delay %v is outside [0, %v)", ErrInvalidConfig, t.DrainProbeDelay, t.DrainGrace)
	case t.AskAway < 0 || t.AskEngaged < 0:
		return fmt.Errorf("%w: ask away timeouts %v, %v must not be negative", ErrInvalidConfig, t.AskAway, t.AskEngaged)
	}
	return nil
}
