package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/domain"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
)

const (
	// readChunk is one read of a check's output: the most a user's
	// machine hands out per read.
	readChunk = 128 << 10
	// stopBound bounds a Kill, and the wait for the seal after it, each on
	// its own: the kill grace plus the output collected after exit.
	stopBound = execenv.SealGrace + 3*time.Second
)

// errYielded ends a check that its attempt gave up on a Yield: the process
// runs on and the next attempt reads it under the same key.
var errYielded = errors.New("monitor: check yielded")

// runCheck runs script under key in w and reads its output to the seal
// within CheckTimeout, counted from when this attempt starts waiting. A
// nil error comes with what the check established. An error is the
// attempt ending first (a Yield, a drain, a timeout or a stop of the
// process): the check is left running, unconcluded, for the attempt that
// takes over, which reads it again from the start under the same key.
func (s *Service) runCheck(ctx context.Context, w execenv.World, key execenv.StartKey, script string, yield <-chan struct{}) (domain.Check, error) {
	p := w.Process()
	// A Start that may have reached the host may have started the
	// process, which the next tick's release of this one reaps.
	sent, err := s.start(ctx, p, key, execenv.Cmd{Script: script})
	c := domain.Check{Started: sent}
	switch {
	case err == nil:
	case ctx.Err() != nil:
		return c, context.Cause(ctx)
	case errors.Is(err, execenv.ErrNotFound):
		c.Gone = true
		return c, nil
	case errors.Is(err, execenv.ErrOffline):
		c.Offline = true
		return c, nil
	case errors.Is(err, execenv.ErrUnavailable):
		c.Fault = domain.Unreachable
		return c, nil
	default:
		c.Fault, c.Detail = domain.StartFailed, err.Error()
		return c, nil
	}
	return s.readCheck(ctx, p, key, c, yield)
}

// start starts cmd under key in p, and once more under the same key when
// the world was out of reach: the same key starts at most one process.
// sent reports whether a Start may have reached the world, which only an
// offline host's first answer rules out.
func (s *Service) start(ctx context.Context, p execenv.Process, key execenv.StartKey, cmd execenv.Cmd) (sent bool, err error) {
	err = p.Start(ctx, key, cmd)
	sent = !errors.Is(err, execenv.ErrOffline)
	if err != nil && sent && ctx.Err() == nil && errors.Is(err, execenv.ErrUnavailable) {
		err = p.Start(ctx, key, cmd)
	}
	return sent, err
}

// readCheck reads key's output from the start into c until the seal. Time
// that runs out while the world does not answer is the world's fault, not
// the command's: the check is not killed, and the release after the commit
// reaps what still runs.
func (s *Service) readCheck(ctx context.Context, p execenv.Process, key execenv.StartKey, c domain.Check, yield <-chan struct{}) (domain.Check, error) {
	rctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	defer kernel.CancelOnClose(rctx, cancel, yield, errYielded)()
	bctx, stopBudget := kernel.ClockTimeout(rctx, s.d.Clock, domain.CheckTimeout)
	defer stopBudget()
	c.Output = &domain.Output{}
	var off int64
	// unreachable: the last read that ended found the world out of reach.
	unreachable := false
	for {
		if bctx.Err() != nil {
			switch {
			case rctx.Err() != nil:
				return c, context.Cause(rctx)
			case unreachable:
				c.Fault = domain.Unreachable
				return c, nil
			}
			return s.killTimedOut(ctx, p, key, c), nil
		}
		ch, err := p.Read(bctx, key, off, int(min(readChunk, domain.MaxOutputBytes+1-off)))
		switch {
		case err == nil:
			unreachable = false
		case bctx.Err() != nil:
			// A read the budget cut short had the world answering its
			// polls, unless it ended on the world being out of reach.
			unreachable = errors.Is(err, execenv.ErrUnavailable)
			continue
		case errors.Is(err, execenv.ErrOffline):
			c.Offline = true
			return c, nil
		case errors.Is(err, execenv.ErrUnavailable):
			// The world is there but out of reach now; the read is from a
			// fixed offset, so another round loses nothing.
			unreachable = true
			_ = kernel.Pause(bctx, s.d.Clock, toolsdomain.WorldRetry) // the loop head reads bctx
			continue
		default:
			// A key that is gone included: the next tick's opening judges
			// whether the world still is.
			c.Fault, c.Detail = domain.ReadFailed, err.Error()
			return c, nil
		}
		c.Output.Add(ch.Data)
		off = ch.Next
		if c.Output.Over() {
			if err := s.kill(ctx, p, key); err != nil {
				s.d.Log.InfoContext(ctx, "monitor: kill a check over its output cap", "key", key, "err", err)
			}
			return c, nil
		}
		if ch.Exit != nil {
			c.Exit = ch.Exit
			return c, nil
		}
	}
}

// killTimedOut kills a check that ran out of time and waits for its seal,
// so the record an attempt taking over reads ends killed as well; the
// output after the kill is not read. The check is an error whatever the
// wait finds; a kill that an offline machine kept for later makes the tick
// offline, and any other failed kill is not waited on.
func (s *Service) killTimedOut(ctx context.Context, p execenv.Process, key execenv.StartKey, c domain.Check) domain.Check {
	c.TimedOut = true
	switch err := s.kill(ctx, p, key); {
	case errors.Is(err, execenv.ErrOffline):
		c.Offline = true
		return c
	case err != nil:
		s.d.Log.InfoContext(ctx, "monitor: kill a check past its time", "key", key, "err", err)
		return c
	}
	wctx, cancel := kernel.ClockTimeout(context.WithoutCancel(ctx), s.d.Clock, stopBound)
	defer cancel()
	if _, err := p.Wait(wctx, key); err != nil {
		s.d.Log.InfoContext(ctx, "monitor: wait for a killed check's seal", "key", key, "err", err)
	}
	return c
}

// kill stops key's process, bounded on its own: the attempt may be ending.
func (s *Service) kill(ctx context.Context, p execenv.Process, key execenv.StartKey) error {
	kctx, cancel := kernel.ClockTimeout(context.WithoutCancel(ctx), s.d.Clock, stopBound)
	defer cancel()
	return p.Kill(kctx, key, domain.KillGrace)
}

// release lets go of key's process record in w: what still runs under it
// is killed and its output deleted. A record already gone, or a release a
// machine keeps until it is back, is done.
func (s *Service) release(ctx context.Context, w execenv.World, key execenv.StartKey) error {
	rctx, cancel := kernel.ClockTimeout(context.WithoutCancel(ctx), s.d.Clock, toolsdomain.ReleaseTimeout)
	defer cancel()
	switch err := w.Process().Release(rctx, key); {
	case err == nil, errors.Is(err, execenv.ErrNotFound), errors.Is(err, execenv.ErrDeferred):
		return nil
	default:
		return err
	}
}

// yielded reports whether yield has closed.
func yielded(yield <-chan struct{}) bool {
	select {
	case <-yield:
		return true
	default:
		return false
	}
}
