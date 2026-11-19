package kernel_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestReadRetryDelay(t *testing.T) {
	for _, c := range []struct {
		failures int
		want     time.Duration
	}{
		{1, 250 * time.Millisecond},
		{2, 500 * time.Millisecond},
		{3, time.Second},
		{6, 8 * time.Second},
		{7, kernel.ReadRetryCap},
		{1 << 30, kernel.ReadRetryCap},
	} {
		if got := kernel.ReadRetryDelay(c.failures); got != c.want {
			t.Errorf("ReadRetryDelay(%d) = %v, want %v", c.failures, got, c.want)
		}
	}
	prev := time.Duration(0)
	for n := 1; n <= 40; n++ {
		d := kernel.ReadRetryDelay(n)
		if d < prev || d <= 0 || d > kernel.ReadRetryCap {
			t.Fatalf("ReadRetryDelay(%d) = %v after %v: want a positive, non-decreasing delay up to the cap", n, d, prev)
		}
		prev = d
	}
}
