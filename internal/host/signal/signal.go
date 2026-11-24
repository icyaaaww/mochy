// Package signal turns the first SIGTERM or SIGINT into one Drain, and
// holds the process shell both binaries run (Serve).
package signal

import (
	"context"
	"errors"
	"os"
	ossignal "os/signal"
	"syscall"

	"github.com/mochyai/mochy/internal/host/app"
	"github.com/mochyai/mochy/internal/host/domain"
)

// Drainer is satisfied by host/app.Drain.
type Drainer interface {
	Run(ctx context.Context) (domain.StopReason, error)
}

// Booter is satisfied by host/app.Boot.
type Booter interface {
	Run(ctx context.Context, in app.BootInput) (*app.Running, error)
}

// ErrPastDeadline: the drain ran out of its budget. The release may still
// be running; the leases hand what it left to the next process, as after a
// crash. Each binary decides how its process ends on it.
var ErrPastDeadline = errors.New("drain ran past its deadline")

// Serve is a binary's process shell. It captures signals before booting,
// so one arriving mid-boot drains the boot; boots once; calls serving
// with the running process; then waits for the first SIGTERM or SIGINT,
// or for ctx to end, and drains once. When non-nil, onDrain runs
// synchronously as soon as SIGTERM, SIGINT, or ctx cancellation triggers
// the drain, before d.Run begins; onDrain is not called when Boot fails
// on its own, and later signals stay captured while draining so they
// neither kill the process nor change its state. r is nil when the boot
// failed and err is that failure; otherwise err is nil, ErrPastDeadline
// or the drain's error.
func Serve(ctx context.Context, b Booter, d Drainer, in app.BootInput,
	serving func(*app.Running), onDrain func()) (*app.Running, error) {
	sigs := make(chan os.Signal, 1)
	ossignal.Notify(sigs, syscall.SIGTERM, os.Interrupt)
	defer ossignal.Stop(sigs)
	return serveOn(ctx, sigs, b, d, in, serving, onDrain)
}

func serveOn(ctx context.Context, sigs <-chan os.Signal, b Booter, d Drainer, in app.BootInput,
	serving func(*app.Running), onDrain func()) (*app.Running, error) {
	abort := make(chan struct{})
	type result struct {
		reason domain.StopReason
		err    error
	}
	drained := make(chan result, 1)
	go func() {
		reason, err := drainOn(ctx, abort, sigs, d, onDrain)
		drained <- result{reason, err}
	}()
	// Boot runs under a non-cancellable ctx so d.Run (beginDrain) is the
	// sole path cancelling Boot's ctx after moving Booting -> Draining;
	// otherwise onDrain cancelling ctx could beat beginDrain and make
	// Boot classify an interrupted boot as a boot failure.
	r, err := b.Run(context.WithoutCancel(ctx), in)
	if err != nil {
		close(abort) // the process has stopped; release the signal watcher
		<-drained
		return nil, err
	}
	serving(r)
	res := <-drained
	if res.err == nil && res.reason == domain.StopDeadline {
		res.err = ErrPastDeadline
	}
	return r, res.err
}

func drainOn(ctx context.Context, abort <-chan struct{}, sigs <-chan os.Signal, d Drainer, onDrain func()) (domain.StopReason, error) {
	select {
	case <-sigs:
	case <-ctx.Done():
	case <-abort:
		return "", nil
	}
	if onDrain != nil {
		onDrain()
	}
	return d.Run(context.WithoutCancel(ctx))
}
