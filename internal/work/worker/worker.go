// Package worker is the in-process entry of work: Start runs the claim
// loop; Drain is called by the host's SIGTERM path.
package worker

import (
	"context"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/work/app"
)

// Config is what the host wires: the ports, the filled kind Registry and
// the Process (holder id and mechanism options).
type Config struct {
	Items   app.Items
	Hints   app.Hints
	Clock   kernel.Clock
	Kinds   *app.Registry
	Process *app.Process
}

// Worker runs the work loops of one process.
type Worker struct {
	cfg   Config
	loops sync.WaitGroup
}

func New(cfg Config) *Worker {
	return &Worker{cfg: cfg}
}

// Start launches the claim loop and returns. Call it once, after every
// kind is registered.
func (w *Worker) Start(ctx context.Context) {
	c := w.cfg
	attempt := app.RunAttempt{Items: c.Items, Clock: c.Clock, Process: c.Process}
	claim := app.ClaimLoop{Items: c.Items, Hints: c.Hints, Clock: c.Clock, Kinds: c.Kinds, Process: c.Process, Attempt: attempt}
	w.run(func() { claim.Run(ctx) })
}

func (w *Worker) run(fn func()) {
	w.loops.Add(1)
	go func() {
		defer w.loops.Done()
		fn()
	}()
}

// Drain stops claiming, lets running attempts yield within grace, cancels
// the rest with app.ErrDraining without ending them (a takeover runs them
// again and counts a retry) and waits for every loop to return (or ctx to
// end). It returns how many attempts did not yield within grace.
func (w *Worker) Drain(ctx context.Context, grace time.Duration) int {
	forced := app.Drain{Process: w.cfg.Process}.Do(ctx, grace)
	done := make(chan struct{})
	go func() {
		w.loops.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return forced
}
