package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/mochyai/mochy/internal/execenv"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
)

// AwaitCall is the base toolrt.AwaitFunc. It works from the Handle alone:
// it reopens the World the handle names and awaits the same process, so the
// same handle gives the same result in any process; a Local handle's call
// runs in this process's memory (awaitLocal). A gone world is a final
// error result; an offline one is returned for work to back off. A ctx ended
// by execdomain.ErrStopped kills the process; any other end only detaches.
func (c *Catalog) AwaitCall(ctx context.Context, sc toolrt.AwaitScope, d tool.Deferred, emit toolrt.Emitter) (toolrt.Outcome, error) {
	if d.Kind != tool.DeferBackground {
		return toolrt.Outcome{}, toolrt.ErrNotAwaitable
	}
	h, err := domain.DecodeHandle(d.Handle)
	if err != nil {
		return errorOutcome(err), nil
	}
	if h.Local {
		return c.awaitLocal(ctx, sc, emit)
	}
	t, ok := c.tools[tool.ToolName(h.Tool)].(toolrt.Resumable)
	if !ok {
		return errorOutcome(fmt.Errorf("%w: %q is not resumable", domain.ErrBadHandle, h.Tool)), nil
	}
	ref, key := execenv.Ref{Provider: h.Provider, Handle: h.RefHandle}, execenv.StartKey(h.StartKey)
	if stopped(ctx) {
		// A stop that came before this attempt must still reach the process.
		return c.stopUnopened(ctx, t, sc, d, emit, ref, key, h.Args)
	}
	w, err := c.worlds.Open(ctx, ref)
	if err != nil && stopped(ctx) {
		return c.stopUnopened(ctx, t, sc, d, emit, ref, key, h.Args) // a stop during the open
	}
	if err != nil {
		return settle(ctx, err)
	}
	full := toolrt.Scope{
		Owner: sc.Owner, Run: sc.Run, RunExec: sc.RunExec, Exec: sc.Exec, Pos: d.Pos,
		World: w, Emit: emit, Hint: sc.Hint,
	}
	o, err := t.Await(ctx, full, key, h.Args)
	switch {
	case err == nil && t.Traits().NoSpill:
		return releasing(w, key)(o, nil)
	case err == nil:
		return releasing(w, key)(shape(ctx, tool.ToolName(h.Tool), w, sc.Exec, o), nil)
	case stopped(ctx):
		return releasing(w, key)(stopBackground(ctx, t, full, key, h.Args))
	}
	return settle(ctx, err)
}

// stopUnopened kills the process of a call stopped before its world was
// opened: it opens the world on a live, bounded ctx and kills there. A
// world that cannot be reached keeps the release for when it can (a
// machine that is offline): the stop then ends the call, as it would had it
// reached the process.
func (c *Catalog) stopUnopened(ctx context.Context, t toolrt.Resumable, sc toolrt.AwaitScope, d tool.Deferred,
	emit toolrt.Emitter, ref execenv.Ref, key execenv.StartKey, args string) (toolrt.Outcome, error) {
	octx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
	defer cancel()
	w, err := c.worlds.Open(octx, ref)
	// Unreachable within the bound (offline, or reconnecting) is the same.
	unreachable := errors.Is(err, execenv.ErrUnavailable) || err != nil && octx.Err() != nil
	if d, ok := c.worlds.(execenv.Deferrer); ok && unreachable {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
		defer cancel()
		if derr := d.DeferRelease(dctx, ref, key); derr != nil {
			return settle(ctx, errors.Join(err, derr))
		}
		return deferredStop(), nil
	}
	if err != nil {
		return settle(ctx, err)
	}
	full := toolrt.Scope{
		Owner: sc.Owner, Run: sc.Run, RunExec: sc.RunExec, Exec: sc.Exec, Pos: d.Pos,
		World: w, Emit: emit, Hint: sc.Hint,
	}
	return releasing(w, key)(stopBackground(ctx, t, full, key, args))
}

// deferredStop is how a stopped call ends when its world could not be
// reached: the release is kept, nothing more of its output is known. The
// text is the old one word for word: Payload's empty output, a newline and
// the stop's error, its timeout joined with the hub's offline error
// (9fe5a2d biz/call_execution.go, tools/exec_command.go stopSession).
func deferredStop() toolrt.Outcome {
	return toolrt.Outcome{Result: textResult("\ncould not confirm the process stopped\nuser machine is offline"), IsError: true}
}

// AwaitPayload is the work payload of one tools.await item.
type AwaitPayload struct {
	Scope    toolrt.AwaitScope `json:"scope"`
	Deferred tool.Deferred     `json:"deferred"`
}

// AwaitBackground continues one background call under the tools.await
// item's lease and says how it ended; run's tools.await job commits that.
type AwaitBackground struct {
	streams ExecStreams
	await   toolrt.AwaitFunc
	stops   ExecStops
}

// NewAwaitBackground continues background calls with await; a stop reaches
// them through stops.
func NewAwaitBackground(streams ExecStreams, await toolrt.AwaitFunc, stops ExecStops) *AwaitBackground {
	return &AwaitBackground{streams: streams, await: await, stops: stops}
}

// Completion is how a background call ended: its result text and the
// outcome its result maps to, cancelled when a stop reached it. Release,
// when set, is the result's Outcome.Release, for after its commit.
type Completion struct {
	Text    string
	Outcome execdomain.Outcome
	Release func(ctx context.Context)
}

var errNoResult = errors.New("tools: await gave no result")

// ErrYielded: the process began draining while the call ran. Await
// detached from the call without killing it, so the item runs again in the
// next process and awaits the same handle.
var ErrYielded = errors.New("tools: await yielded to another process")

// Await opens a new stream generation and awaits the call. ok is false
// when the call already ended (a redo after the commit, or the rerun a
// stop woke): nothing is left to commit. When yield closes first, Await
// detaches and returns ErrYielded; a result that arrived anyway is still
// returned. A stop reaches the call through execution's StopWatch, watched
// before the exec row is read, so the process is killed whether the stop
// came before the attempt or during it. A call a stop reached ends
// cancelled whatever its result says: the stop's record, when the end reads
// one, only says why, and a stop whose record was redone or never written
// still stopped it.
//
// hint, when set, reports that the call's command may be waiting for
// input (Scope.Hint).
func (b *AwaitBackground) Await(ctx context.Context, p AwaitPayload, lease kernel.LeaseRef, yield <-chan struct{},
	hint func(tail string)) (c Completion, ok bool, err error) {
	p.Scope.Hint = hint
	l := lease
	p.Scope.Lease = &l
	// The reads run on ctx: the watched one is already cancelled when the
	// stop came before this attempt, and the stop must still reach the call.
	wctx, release := b.stops.Watch(ctx, p.Scope.Exec, p.Scope.Owner)
	defer release()
	cause, err := b.stops.Stopping(ctx, p.Scope.Exec)
	if err != nil {
		return Completion{}, false, err
	}
	emit, err := b.streams.OpenAttempt(ctx, p.Scope.Exec, lease)
	if errors.Is(err, execdomain.ErrAlreadyEnded) {
		return Completion{}, false, nil
	}
	if err != nil {
		return Completion{}, false, err
	}
	actx, cancel := context.WithCancelCause(wctx)
	defer cancel(nil)
	if cause != nil {
		cancel(cause)
	}
	stop := detachOnYield(actx, cancel, yield)
	defer stop()
	o, err := b.await(actx, p.Scope, p.Deferred, emit)
	if err != nil {
		if errors.Is(context.Cause(actx), ErrYielded) {
			return Completion{}, false, ErrYielded
		}
		return Completion{}, false, err
	}
	if o.Deferred != nil || o.Result == nil {
		return Completion{}, false, errNoResult
	}
	c = Completion{Text: resultText(o.Result), Outcome: CallOutcome(o), Release: o.Release}
	if stopped(actx) {
		c.Outcome = execdomain.Outcome{Status: execdomain.Cancelled}
	}
	return c, true, nil
}

// detachOnYield cancels the await with ErrYielded once yield closes. The
// cause is not execdomain.ErrStopped, so the world process is detached, not
// killed.
func detachOnYield(ctx context.Context, cancel context.CancelCauseFunc, yield <-chan struct{}) (stop func()) {
	done := make(chan struct{})
	go func() {
		select {
		case <-yield:
			cancel(ErrYielded)
		case <-ctx.Done():
		case <-done:
		}
	}()
	return func() { close(done) }
}

// ReleaseCancelled releases the background call whose await item a stop
// cancelled before any attempt ran it: an in-process call still held here is
// aborted at once, and a world process has its release kept by its provider
// once the world is reachable. A provider that keeps no release or a payload
// without a valid handle does nothing.
func (c *Catalog) ReleaseCancelled(ctx context.Context, payload []byte) error {
	p, err := DecodeAwait(payload)
	if err != nil {
		return err
	}
	h, err := domain.DecodeHandle(p.Deferred.Handle)
	if err != nil {
		return nil
	}
	if h.Local {
		c.AbortDetached(p.Scope.Exec)
		return nil
	}
	d, ok := c.worlds.(execenv.Deferrer)
	if !ok {
		return nil
	}
	err = d.DeferRelease(ctx, execenv.Ref{Provider: h.Provider, Handle: h.RefHandle}, execenv.StartKey(h.StartKey))
	if errors.Is(err, execenv.ErrUnsupported) || errors.Is(err, execenv.ErrNotFound) {
		return nil
	}
	return err
}
