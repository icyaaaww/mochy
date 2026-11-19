// Package clocktest is the contract suite every kernel.Clock provider runs.
package clocktest

import (
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// NewClock returns a fresh clock and a function that advances it by at
// least d: a real sleep for wall, AdvanceTo(Now().Add(d)) for logical.
type NewClock func(t *testing.T) (c kernel.Clock, advance func(d time.Duration))

// d is the unit timer duration. Cases that assert "not yet fired" leave
// several d of slack so a loaded machine cannot fail a wall clock.
const d = 200 * time.Millisecond

// wait bounds every blocking receive; a correct provider is far quicker.
const wait = 5 * time.Second

// Run runs the contract cases against the provider.
func Run(t *testing.T, newClock NewClock) {
	cases := []struct {
		name string
		run  func(t *testing.T, c kernel.Clock, advance func(time.Duration))
	}{
		{"now_monotonic_sequential", nowMonotonicSequential},
		{"now_monotonic_concurrent", nowMonotonicConcurrent},
		{"timer_not_early", timerNotEarly},
		{"timer_not_before_advance", timerNotBeforeAdvance},
		{"timer_zero_or_negative", timerZeroOrNegative},
		{"timer_fires_once", timerFiresOnce},
		{"stop_before_fire", stopBeforeFire},
		{"stop_after_due_unreceived", stopAfterDueUnreceived},
		{"stop_after_received", stopAfterReceived},
		{"timers_deadline_order", timersDeadlineOrder},
		{"concurrent_timer_ops", concurrentTimerOps},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, advance := newClock(t)
			tc.run(t, c, advance)
		})
	}
}

func receive(t *testing.T, tm kernel.Timer) time.Time {
	t.Helper()
	select {
	case v := <-tm.C():
		return v
	case <-time.After(wait):
		t.Fatal("timer did not fire")
		return time.Time{}
	}
}

func assertEmpty(t *testing.T, tm kernel.Timer, why string) {
	t.Helper()
	select {
	case v := <-tm.C():
		t.Fatalf("%s: got value %v, want none", why, v)
	default:
	}
}

func nowMonotonicSequential(t *testing.T, c kernel.Clock, _ func(time.Duration)) {
	prev := c.Now()
	for i := 0; i < 1000; i++ {
		now := c.Now()
		if now.Before(prev) {
			t.Fatalf("call %d: %v before %v", i, now, prev)
		}
		prev = now
	}
}

func nowMonotonicConcurrent(t *testing.T, c kernel.Clock, _ func(time.Duration)) {
	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			prev := c.Now()
			for i := 0; i < 500; i++ {
				now := c.Now()
				if now.Before(prev) {
					errs <- now.String() + " before " + prev.String()
					return
				}
				prev = now
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
