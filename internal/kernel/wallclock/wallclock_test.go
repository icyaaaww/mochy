package wallclock_test

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/clocktest"
	"github.com/mochyai/mochy/internal/kernel/wallclock"
)

func TestContract(t *testing.T) {
	t.Parallel()
	clocktest.Run(t, func(*testing.T) (kernel.Clock, func(time.Duration)) {
		return wallclock.Clock{}, time.Sleep
	})
}

func TestNowKeepsMonotonicReading(t *testing.T) {
	now := wallclock.Clock{}.Now()
	if now.String() == now.Round(0).String() { // String prints "m=" only with a monotonic reading
		t.Fatal("Now() has no monotonic reading")
	}
}
