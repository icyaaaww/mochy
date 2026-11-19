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

// DrainOnSignal captures SIGTERM and SIGINT and drains once on the first
// of them, or when ctx ends (desktop exit). Later signals stay captured so
// they neither kill the process nor change its state.
func DrainOnSignal(ctx context.Context, d Drainer) (domain.StopReason, error) {
	sigs := make(chan os.Signal, 1)
	ossignal.Notify(sigs, syscall.SIGTERM, os.Interrupt)
	defer ossignal.Stop(sigs)
	return drainOn(ctx, sigs, d)
}

// Booter is satisfied by host/app.Boot.
type Booter interface {
	Run(ctx context.Context, in app.BootInput) (*app.Running, error)
}

// ErrPastDeadline: the drain ran out of its budget. The process should
// exit 1 at once, as a crash would; the leases hand what is left to the
// next process.
var ErrPastDeadline = errors.New("drain ran past its deadline")

// Serve is a binary's process shell. It captures signals before booting,
// so one arriving mid-boot drains the boot; boots once; calls serving
// with the running process; then waits for the first SIGTERM or SIGINT,
// or for ctx to end, and drains once. r is nil when the boot failed and
// err is that failure; otherwise err is nil, ErrPastDeadline or the
// drain's error.
func Serve(ctx context.Context, b Booter, d Drainer, in app.BootInput, serving func(*app.Running)) (r *app.Running, err error) {
	sigCtx, stop := context.WithCancel(ctx)
	defer stop()
	type result struct {
		reason domain.StopReason
		err    error
	}
	drained := make(chan result, 1)
	go func() {
		reason, err := DrainOnSignal(sigCtx, d)
		drained <- result{reason, err}
	}()
	r, err = b.Run(ctx, in)
	if err != nil {
		stop() // the process has stopped; release the signal watcher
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

func drainOn(ctx context.Context, sigs <-chan os.Signal, d Drainer) (domain.StopReason, error) {
	select {
	case <-sigs:
	case <-ctx.Done():
	}
	return d.Run(context.WithoutCancel(ctx))
}
