package clocktest

import (
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func timerNotEarly(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	due := c.Now().Add(d)
	tm := c.NewTimer(d)
	advance(d)
	if v := receive(t, tm); v.Before(due) {
		t.Fatalf("fired with %v, before deadline %v", v, due)
	}
	if now := c.Now(); now.Before(due) {
		t.Fatalf("Now() = %v after fire, before deadline %v", now, due)
	}
}

func timerNotBeforeAdvance(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	tm := c.NewTimer(4 * d)
	advance(d)
	assertEmpty(t, tm, "after advancing a quarter of d")
	advance(3 * d)
	receive(t, tm)
}

func timerZeroOrNegative(t *testing.T, c kernel.Clock, _ func(time.Duration)) {
	for _, dur := range []time.Duration{0, -time.Second} {
		receive(t, c.NewTimer(dur))
	}
}

func timerFiresOnce(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	tm := c.NewTimer(d)
	advance(d)
	receive(t, tm)
	advance(d)
	advance(d)
	assertEmpty(t, tm, "after the single fire")
}

func stopBeforeFire(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	tm := c.NewTimer(d)
	if !tm.Stop() {
		t.Fatal("Stop before fire = false, want true")
	}
	advance(2 * d)
	assertEmpty(t, tm, "after Stop")
}

func stopAfterDueUnreceived(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	tm := c.NewTimer(d)
	advance(d)
	if !tm.Stop() {
		t.Fatal("Stop after due but unreceived = false, want true")
	}
	assertEmpty(t, tm, "after Stop of a due timer")
}

func stopAfterReceived(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	tm := c.NewTimer(d)
	advance(d)
	receive(t, tm)
	for i := 0; i < 2; i++ {
		if tm.Stop() {
			t.Fatalf("Stop call %d after receive = true, want false", i+1)
		}
	}
}

func timersDeadlineOrder(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	// Created out of deadline order; units[i] is a multiple of d.
	units := []int{3, 1, 2, 2}
	timers := make([]kernel.Timer, len(units))
	for i, u := range units {
		timers[i] = c.NewTimer(time.Duration(u) * d)
	}
	advance(3 * d)
	got := make(map[int][]time.Time)
	for i, tm := range timers {
		got[units[i]] = append(got[units[i]], receive(t, tm))
	}
	for u := 1; u < 3; u++ {
		for _, a := range got[u] {
			for _, b := range got[u+1] {
				if b.Before(a) {
					t.Fatalf("deadline %dd fired with %v, before %dd's %v", u+1, b, u, a)
				}
			}
		}
	}
}

func concurrentTimerOps(t *testing.T, c kernel.Clock, advance func(time.Duration)) {
	var wg sync.WaitGroup
	stopped := make(chan kernel.Timer, 8*20)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				tm := c.NewTimer(time.Duration(1+i%3) * d)
				c.Now()
				if !tm.Stop() {
					t.Error("Stop of an unreceived timer = false, want true")
				}
				stopped <- tm
			}
		}()
	}
	wg.Add(1)
	go func() { defer wg.Done(); advance(d) }()
	wg.Wait()
	close(stopped)
	advance(4 * d)
	for tm := range stopped {
		assertEmpty(t, tm, "stopped timer")
	}
}
