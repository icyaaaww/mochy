package stream

import (
	"context"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
)

// errRestarted: Follow restarted from zero because the cursor turned
// invalid mid-stream; the client's view is lost.
var errRestarted = errors.New("stream: cursor invalidated")

// run writes the chunks of follow from p.Cursor: silently before
// p.ShowFrom, then each under its old id, with the replay_end marker of a
// resume once the chunk at p.LiveOffset is out, and the terminal event at
// the Seal after closing every open stream; a run that ended incomplete
// gets its held close without an id (encoder.flush).
func run(ctx context.Context, out *sse, s Started, p Plan, follow Follow) error {
	e := &encoder{write: out.event, prog: newProgress(ctx, s.Subagents, out.event)}
	defer e.prog.stop()
	if s.Sign != nil {
		e.sign = func(key string) (string, error) { return s.Sign(ctx, key) }
	}
	pending := p.Resumed
	marker := func(seq int64) error {
		if !pending || seq < p.LiveOffset {
			return nil
		}
		pending = false
		// A held close is backlog: it goes before the marker.
		if err := e.flush(true); err != nil {
			return err
		}
		// No value, as the old marker (events.NewCustomEvent without one).
		return out.event(noID, runevent.Event{Type: runevent.Custom, Name: ReplayEndName})
	}
	if err := marker(p.ShowFrom - 1); err != nil {
		return err
	}
	for it, err := range follow(ctx, p.Cursor) {
		if err != nil {
			return err
		}
		if it.Chunk == nil {
			return errRestarted
		}
		c := *it.Chunk
		// A takeover can begin inside the silent prefix chosen by the
		// reconnect plan.  Replaying that GenStart would reset the encoder
		// without telling the client, leaving the first visible chunk
		// without its stream start.  The cursor is no longer a safe resume
		// point; make the client reconnect and resync instead.
		if e.seen && c.Kind == domain.ChunkGenStart && c.Gen > e.gen && c.Seq < p.ShowFrom {
			return errRestarted
		}
		e.silent = c.Seq < p.ShowFrom
		if c.Kind == domain.ChunkSeal {
			if err := e.flush(c.Outcome.Status == domain.Completed); err != nil {
				return err
			}
			if err := marker(c.Seq); err != nil {
				return err
			}
			e.prog.stop()
			if err := e.closeAll(); err != nil {
				return err
			}
			return out.event(noID, Terminal(c.Outcome, s.Thread, s.Run))
		}
		if err := e.chunk(c, EventID(c, it.Live)); errors.Is(err, errUndecodable) {
			return e.undecodable(out, err)
		} else if err != nil {
			return err
		}
		if !e.silent {
			if err := marker(c.Seq); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return errNoSeal
}

// undecodable ends the stream at a chunk that does not decode as the old
// follow did (main 403602b): every open stream closed, then RUN_ERROR
// internal_error with the cause.
func (e *encoder) undecodable(out *sse, err error) error {
	e.silent = false
	e.prog.stop()
	if err := e.closeAll(); err != nil {
		return err
	}
	return out.event(noID, runevent.NewRunError(CodeInternal, loop.FailureText(runevent.FailureInternal, "", err.Error())))
}
