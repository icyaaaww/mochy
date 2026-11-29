package sse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// stream writes one response. Data chunk payloads are AG-UI events encoded
// by their writers and pass through as they are.
type stream struct {
	w      io.Writer
	rc     *http.ResponseController
	status app.StatusView
}

// errLost wraps an error of the Follow sequence: the stream, not the
// execution, is lost.
var errLost = errors.New("sse: stream lost")

type step struct {
	it  app.FollowItem
	err error
}

// run writes the protocol frame, then every item of seq, with a keepalive
// comment every Keepalive from then on. It returns at the Seal, on the
// first error (a Follow error wrapped in errLost), or when ctx ends.
func (s *stream) run(ctx context.Context, seq iter.Seq2[app.FollowItem, error]) error {
	if err := s.protocol(); err != nil {
		return err
	}
	steps := make(chan step)
	go func() {
		defer close(steps)
		for it, err := range seq {
			select {
			case steps <- step{it, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	t := time.NewTicker(Keepalive)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
			if err := s.write([]byte(": keepalive\n\n")); err != nil {
				return err
			}
		case st, ok := <-steps:
			switch {
			case !ok:
				return nil
			case st.err != nil:
				return fmt.Errorf("%w: %w", errLost, st.err)
			}
			if err := s.item(st.it); err != nil {
				return err
			}
		}
	}
}

func (s *stream) protocol() error {
	ev, err := runevent.NewCustom(ProtocolName, map[string]int{"version": runevent.ProtocolVersion})
	if err != nil {
		return err
	}
	return s.event("", ev)
}

func (s *stream) item(it app.FollowItem) error {
	if it.Chunk == nil { // an unknown cursor: replay from zero
		return s.event("", runevent.RoundReset(0))
	}
	c := it.Chunk
	id := FormatCursor(kernel.Cursor{Gen: c.Gen, Offset: c.Seq})
	switch c.Kind {
	case domain.ChunkGenStart:
		if c.Kept != "" {
			return s.event(id, runevent.PreservedRound(c.Round, string(c.Kept)))
		}
		return s.event(id, runevent.RoundReset(c.Round))
	case domain.ChunkSeal:
		return s.event(id, s.closing(c.Outcome))
	case domain.ChunkData:
		return s.frame(id, c.Payload)
	}
	return nil // Round chunks are bookkeeping
}

// closing is the terminal event of an outcome: RUN_FINISHED for completed
// and cancelled, RUN_ERROR with the failure kind otherwise (internal when
// the outcome has none, as a timed out one may).
func (s *stream) closing(o domain.Outcome) runevent.Event {
	switch o.Status {
	case domain.Completed, domain.Cancelled:
		return runevent.NewRunFinished(string(s.status.Branch), string(s.status.RootRun))
	}
	kind := o.FailureKind
	if kind == "" {
		kind = runevent.FailureInternal
	}
	return runevent.NewRunError(kind, o.Reason)
}

func (s *stream) event(id string, ev runevent.Event) error {
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return s.frame(id, b)
}

// frame writes one SSE event; a payload line break starts a new data line.
func (s *stream) frame(id string, data []byte) error {
	var b bytes.Buffer
	if id != "" {
		fmt.Fprintf(&b, "id: %s\n", id)
	}
	for line := range bytes.Lines(data) {
		b.WriteString("data: ")
		b.Write(bytes.TrimRight(line, "\r\n"))
		b.WriteByte('\n')
	}
	if len(data) == 0 {
		b.WriteString("data:\n")
	}
	b.WriteByte('\n')
	return s.write(b.Bytes())
}

// write sends one frame under WriteTimeout and flushes it.
func (s *stream) write(b []byte) error {
	if err := s.rc.SetWriteDeadline(time.Now().Add(WriteTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	if _, err := s.w.Write(b); err != nil {
		return err
	}
	if err := s.rc.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	return nil
}
