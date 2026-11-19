package app

import (
	"context"
	"errors"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// follow reads key's output from tl.End() into tl, reporting each chunk
// to sc.Emit when set, until the command exits or ctx ends. watch, when
// set, runs once the output past offset seen went quiet for
// AwaitInputSilence on what looks like a prompt; its error ends follow.
func follow(ctx context.Context, sc toolrt.Scope, key execenv.StartKey, tl *domain.Tail, clock kernel.Clock,
	seen int64, watch func(*domain.Tail) error) (*execenv.Exit, error) {
	prompt := domain.PromptAfter(seen)
	last, check := clock.Now(), watch != nil
	for {
		rctx, cancel := ctx, context.CancelFunc(func() {})
		if check {
			rctx, cancel = clockTimeout(ctx, clock, last.Add(domain.AwaitInputSilence).Sub(clock.Now()))
		}
		c, err := sc.World.Process().Read(rctx, key, tl.End(), 1<<16)
		cancel()
		if err != nil && ctx.Err() == nil && rctx.Err() != nil {
			// Quiet for the silence: judge it once, then wait for output.
			check = false
			if prompt.Due(tl, clock.Now().Sub(last)) {
				if err := watch(tl); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err != nil && errors.Is(err, execenv.ErrUnavailable) {
			// The world is there but could not be reached now: the read is
			// from a fixed offset, so another round loses nothing. A call
			// that stays unreachable past its yield goes to the background,
			// where the machine's own offline wait takes over.
			if err := pause(ctx, clock, domain.WorldRetry); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(c.Data) > 0 {
			tl.Add(c.Data)
			last, check = clock.Now(), watch != nil
			if sc.Emit != nil {
				if err := sc.Emit.Output(sc.Exec, c.Data); err != nil {
					return nil, err
				}
				if err := sc.Emit.Progress(sc.Exec, tool.Progress{Bytes: tl.End()}); err != nil {
					return nil, err
				}
			}
		}
		if c.Exit != nil {
			return c.Exit, nil
		}
	}
}

// pause waits d, or less when ctx ends first.
func pause(ctx context.Context, clock kernel.Clock, d time.Duration) error {
	t := clock.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C():
		return nil
	}
}

// clockTimeout is ctx cancelled once d has passed on clock.
func clockTimeout(ctx context.Context, clock kernel.Clock, d time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	t := clock.NewTimer(max(d, 0))
	go func() {
		defer t.Stop()
		select {
		case <-t.C():
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

// saveTimeout bounds saving a read's full output (910e189 execEnvTimeout).
const saveTimeout = 30 * time.Second

// saveOutput saves out, the output a read of session took from offset
// from, when it is over the budget, and returns the line that says where
// it went or why it could not be saved; empty when it fits.
func saveOutput(ctx context.Context, w execenv.World, session string, from int64, out string, maxTokens int) string {
	if !domain.NeedsTruncation(out, maxTokens) {
		return ""
	}
	if w == nil || !w.Capabilities().FS {
		return domain.UnsavedNote(domain.UnsavedNoWorld)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
	defer cancel()
	path := domain.ExecSpillPath(session, from)
	if err := spill(ctx, w, path, out); err != nil {
		return domain.UnsavedNote(err.Error())
	}
	return domain.SavedNote(path)
}
