// Package wallclock is the production kernel.Clock: it wraps time.Now and
// time.NewTimer and keeps the monotonic reading of every returned time.
// The one-shot Stop semantics rely on synchronous timer channels (go >= 1.23
// in go.mod, no asynctimerchan godebug).
package wallclock

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Clock reads the wall clock. The zero value is ready to use.
type Clock struct{}

// Now returns time.Now(), monotonic reading included.
func (Clock) Now() time.Time { return time.Now() }

// NewTimer returns a timer backed by time.NewTimer.
func (Clock) NewTimer(d time.Duration) kernel.Timer { return timer{t: time.NewTimer(d)} }

type timer struct{ t *time.Timer }

func (t timer) C() <-chan time.Time { return t.t.C }

func (t timer) Stop() bool { return t.t.Stop() }
