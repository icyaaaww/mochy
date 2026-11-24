package signal

import (
	"context"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/host/domain"
)

type drainer struct{ calls atomic.Int32 }

func (d *drainer) Run(ctx context.Context) (domain.StopReason, error) {
	d.calls.Add(1)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return domain.StopDrained, nil
}

func TestDrainOn(t *testing.T) {
	cases := []struct {
		name    string
		trigger func(sigs chan os.Signal, cancel context.CancelFunc)
	}{
		{"sigterm", func(s chan os.Signal, _ context.CancelFunc) { s <- syscall.SIGTERM }},
		{"sigint", func(s chan os.Signal, _ context.CancelFunc) { s <- os.Interrupt }},
		{"ctx end drains with a live ctx", func(_ chan os.Signal, c context.CancelFunc) { c() }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sigs := make(chan os.Signal, 1)
			d := &drainer{}
			done := make(chan domain.StopReason)
			go func() {
				r, err := drainOn(ctx, nil, sigs, d, nil)
				if err != nil {
					t.Error(err)
				}
				done <- r
			}()
			c.trigger(sigs, cancel)
			select {
			case r := <-done:
				if r != domain.StopDrained || d.calls.Load() != 1 {
					t.Fatalf("reason %q, calls %d", r, d.calls.Load())
				}
			case <-time.After(5 * time.Second):
				t.Fatal("drain not triggered")
			}
		})
	}
}

func TestNoSignalNoDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		d := &drainer{}
		done := make(chan struct{})
		go func() { defer close(done); _, _ = drainOn(ctx, nil, make(chan os.Signal), d, nil) }()
		synctest.Wait()
		if n := d.calls.Load(); n != 0 {
			t.Fatalf("drained %d times without a trigger", n)
		}
		cancel()
		<-done
		if n := d.calls.Load(); n != 1 {
			t.Fatalf("drained %d times after cancellation", n)
		}
	})
}

func TestDrainOnAbortSkipsDrainAndHook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		abort := make(chan struct{})
		d := &drainer{}
		hooked := false
		done := make(chan struct{})
		go func() {
			defer close(done)
			_, _ = drainOn(t.Context(), abort, make(chan os.Signal), d, func() { hooked = true })
		}()
		synctest.Wait()
		close(abort)
		<-done
		if hooked || d.calls.Load() != 0 {
			t.Fatalf("hooked=%v calls=%d, want false and 0 on abort", hooked, d.calls.Load())
		}
	})
}
