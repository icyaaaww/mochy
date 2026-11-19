package signal

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
)

type booter struct {
	err    error
	onBoot func()
}

func (b booter) Run(context.Context, app.BootInput) (*app.Running, error) {
	if b.onBoot != nil {
		b.onBoot()
	}
	if b.err != nil {
		return nil, b.err
	}
	return &app.Running{}, nil
}

type fixedDrain struct {
	reason domain.StopReason
	err    error
	calls  atomic.Int32
}

func (d *fixedDrain) Run(context.Context) (domain.StopReason, error) {
	d.calls.Add(1)
	return d.reason, d.err
}

// serve runs Serve with ctx cancelled once serving is called, standing in
// for the first signal.
func serve(t *testing.T, b Booter, d Drainer) (r *app.Running, err error, served bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r, err = Serve(ctx, b, d, app.BootInput{}, func(*app.Running) { served = true; cancel() })
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")
	}
	return r, err, served
}

func TestServeDrainsOnceAfterServing(t *testing.T) {
	d := &fixedDrain{reason: domain.StopDrained}
	r, err, served := serve(t, booter{}, d)
	if r == nil || err != nil || !served || d.calls.Load() != 1 {
		t.Fatalf("running %v, err %v, served %v, drains %d", r, err, served, d.calls.Load())
	}
}

func TestServePastDeadline(t *testing.T) {
	r, err, _ := serve(t, booter{}, &fixedDrain{reason: domain.StopDeadline})
	if r == nil || !errors.Is(err, ErrPastDeadline) {
		t.Fatalf("running %v, err %v; want ErrPastDeadline", r, err)
	}
}

func TestServeReturnsTheDrainError(t *testing.T) {
	boom := errors.New("release failed")
	r, err, _ := serve(t, booter{}, &fixedDrain{err: boom})
	if r == nil || !errors.Is(err, boom) {
		t.Fatalf("running %v, err %v; want %v", r, err, boom)
	}
}

func TestServeBootFailureReleasesTheWatcher(t *testing.T) {
	boom := errors.New("store locked")
	d := &fixedDrain{reason: domain.StopDrained}
	r, err, served := serve(t, booter{err: boom}, d)
	if r != nil || !errors.Is(err, boom) || served {
		t.Fatalf("running %v, err %v, served %v; want nil, %v, false", r, err, served, boom)
	}
}

// A signal during boot drains it: the watcher is armed before Boot runs.
func TestServeSignalDuringBootDrains(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	d := &fixedDrain{reason: domain.StopDrained}
	b := booter{onBoot: cancel}
	r, err := Serve(ctx, b, d, app.BootInput{}, func(*app.Running) {})
	if r == nil || err != nil || d.calls.Load() != 1 {
		t.Fatalf("running %v, err %v, drains %d", r, err, d.calls.Load())
	}
}
