package testkit

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// fatalRecorder stands in for a test so a helper's failure can be observed:
// Fatalf records the message and ends the goroutine as testing.T does.
type fatalRecorder struct {
	testing.TB
	failed bool
	msg    string
}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.failed, r.msg = true, fmt.Sprintf(format, args...)
	runtime.Goexit()
}

// recordFatal runs fn against a fatalRecorder on its own goroutine, as Fatalf
// must end the goroutine that calls it, and returns the recorder once fn ended.
func recordFatal(fn func(tb testing.TB)) *fatalRecorder {
	r := &fatalRecorder{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn(r)
	}()
	<-done
	return r
}

func TestEventuallyReturnsOnceTrue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		r := recordFatal(func(tb testing.TB) {
			Eventually(tb, "third call", Patience, func() bool { calls++; return calls == 3 })
		})
		if r.failed {
			t.Fatalf("failed: %s", r.msg)
		}
		if calls != 3 {
			t.Fatalf("cond called %d times, want 3: it must stop at the first true", calls)
		}
		if waited := time.Since(start); waited >= Patience {
			t.Fatalf("waited %v, want well under the timeout", waited)
		}
	})
}

func TestEventuallyTimesOutWithFatalf(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		start := time.Now()
		r := recordFatal(func(tb testing.TB) {
			Eventually(tb, "the run to finish", Patience, func() bool { calls++; return false })
		})
		waited := time.Since(start)
		if !r.failed {
			t.Fatal("never-true condition passed")
		}
		if waited < Patience {
			t.Fatalf("gave up after %v, want the full %v", waited, Patience)
		}
		if calls < 2 {
			t.Fatalf("cond called %d times, want polling", calls)
		}
		if !strings.Contains(r.msg, "the run to finish") || !strings.Contains(r.msg, Patience.String()) {
			t.Fatalf("message %q should name what was awaited and how long", r.msg)
		}
	})
}

func TestEventuallyZeroTimeoutChecksOnce(t *testing.T) {
	calls := 0
	r := recordFatal(func(tb testing.TB) {
		Eventually(tb, "ready", 0, func() bool { calls++; return false })
	})
	if !r.failed || calls != 1 {
		t.Fatalf("failed=%v calls=%d, want a failure after one check", r.failed, calls)
	}
}

func TestEventuallyTrueAtDeadlinePasses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const timeout = time.Second
		deadline := time.Now().Add(timeout)
		r := recordFatal(func(tb testing.TB) {
			Eventually(tb, "deadline", timeout, func() bool { return !time.Now().Before(deadline) })
		})
		if r.failed {
			t.Fatalf("condition true at the deadline failed: %s", r.msg)
		}
	})
}

func TestEventuallyNoErrorReportsLastError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		r := recordFatal(func(tb testing.TB) {
			EventuallyNoError(tb, "rows to settle", time.Second, func() error {
				calls++
				return fmt.Errorf("have %d rows, want 3", calls)
			})
		})
		if !r.failed {
			t.Fatal("always-failing check passed")
		}
		last := fmt.Sprintf("have %d rows, want 3", calls)
		if !strings.Contains(r.msg, "rows to settle") || !strings.Contains(r.msg, last) {
			t.Fatalf("message %q should name the wait and carry the last error %q", r.msg, last)
		}
	})
}
