package domain

import (
	"math"
	"testing"
	"time"
)

// Old TestRetryBackoff: the waits double from 500ms to at most 32s, with up
// to a quarter more.
func TestRetryBackoff(t *testing.T) {
	for attempt, base := range map[int]time.Duration{1: 500 * time.Millisecond, 2: time.Second, 6: 16 * time.Second,
		7: 32 * time.Second, 10: 32 * time.Second, 64: 32 * time.Second,
		// No count, however absurd, gives a shorter or a longer wait.
		0: 500 * time.Millisecond, -5: 500 * time.Millisecond, math.MaxInt: 32 * time.Second, math.MinInt: 500 * time.Millisecond} {
		for range 50 {
			if d := DefaultRetryPolicy().Delay(attempt); d < base || d > base+base/4 {
				t.Fatalf("Backoff(%d) = %v, want %v..%v", attempt, d, base, base+base/4)
			}
		}
	}
}

// A channel gets ten retries; a suspect one gets one, only while a channel
// neither spent nor suspect is left to go to and the user did not choose it.
func TestRetryBudget(t *testing.T) {
	for _, c := range []struct {
		marked, healthyLeft, chosen bool
		want                        int
	}{
		{false, true, false, MaxRetries},
		{true, true, false, SuspectRetries},
		{true, false, false, MaxRetries},
		{true, true, true, MaxRetries},
	} {
		if got := DefaultRetryPolicy().Budget(c.marked, c.healthyLeft, c.chosen); got != c.want {
			t.Fatalf("RetryBudget(%v, %v, %v) = %d, want %d", c.marked, c.healthyLeft, c.chosen, got, c.want)
		}
	}
}
