package stream

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// errUndecodable: a stored chunk does not decode. A reconnect would read
// it again, so the stream ends with RUN_ERROR, not as a lost one.
var errUndecodable = errors.New("stream: undecodable chunk")

// noID marks an event written without an id: lifecycle events, replay_end
// and the closes before a terminal event.
const noID = -1

// emit writes one event with its old id (noID for none).
type emit func(id int64, ev any) error

// encoder re-encodes native chunks. It tracks the streams the old client sees
// open, so it can close them in the old order, and the open round's
// assistant message, which a round_discard names. Silent, it only tracks.
type encoder struct {
	write  emit
	silent bool
	// sign signs a stored image key for the client; nil leaves URLs.
	sign func(key string) (string, error)
	// prog shows the sub-agent rounds of the Agent calls shown; nil
	// shows none.
	prog *progress

	// asked holds the questions shown pending and not yet settled, in
	// ask order, which a new gen re-shows.
	asked []runevent.AskUserQuestion
	// called: the open round started a tool call. held is the
	// TEXT_MESSAGE_END of a round without calls, written once the next
	// chunk shows whether the round ended the run (see hold).
	called bool
	held   *heldEvent

	seen      bool
	gen       int64 // gen of the first chunk seen; a later GenStart discards
	msg       string
	reasoning string
	text      bool
	calls     []string // open tool calls in START order
}

// chunk encodes c under id; c is not the Seal (see end).
func (e *encoder) chunk(c domain.Chunk, id int64) error {
	if err := e.flush(true); err != nil {
		return err
	}
	first := !e.seen
	if first {
		e.seen, e.gen = true, c.Gen
	}
	switch c.Kind {
	case domain.ChunkGenStart:
		if c.Kept != "" {
			if err := e.event(runevent.PreservedRound(c.Round, string(c.Kept)), id); err != nil {
				return err
			}
		}
		if first || c.Gen <= e.gen {
			return nil
		}
		e.gen = c.Gen
		return e.restart(id)
	case domain.ChunkRound:
		e.msg = ""
	case domain.ChunkData:
		return e.data(c.Payload, id)
	}
	return nil
}

func (e *encoder) data(payload []byte, id int64) error {
	var ev runevent.Event
	if err := json.Unmarshal(payload, &ev); err != nil {
		return fmt.Errorf("%w: payload: %w", errUndecodable, err)
	}
	return e.event(ev, id)
}

// event encodes ev under id.
func (e *encoder) event(ev runevent.Event, id int64) error {
	switch ev.Type {
	case runevent.ReasoningStart:
		e.open(ev.MessageID)
	case runevent.ReasoningMessageStart:
		e.reasoning = ev.MessageID
	case runevent.ReasoningMessageEnd, runevent.ReasoningEnd:
		e.reasoning = ""
	case runevent.TextMessageStart:
		e.open(ev.MessageID)
		e.text = true
	case runevent.TextMessageEnd:
		hold := !e.called && !e.silent
		e.text = false
		e.settle()
		if hold {
			e.held = &heldEvent{id: id, ev: ev}
			return nil
		}
	case runevent.ToolCallStart:
		e.called = true
		e.open(ev.ParentID)
		if !slices.Contains(e.calls, ev.ToolCallID) {
			e.calls = append(e.calls, ev.ToolCallID)
		}
	case runevent.ToolCallEnd:
		e.calls = slices.DeleteFunc(e.calls, func(c string) bool { return c == ev.ToolCallID })
		e.settle()
	case runevent.ToolCallResult:
		e.settleAsk(ev.ToolCallID)
		e.prog.settle(ev.ToolCallID)
		if slices.Contains(e.calls, ev.ToolCallID) {
			if err := e.out(id, runevent.NewToolCallEnd(ev.ToolCallID)); err != nil {
				return err
			}
			e.calls = slices.DeleteFunc(e.calls, func(c string) bool { return c == ev.ToolCallID })
		}
	case runevent.Custom:
		return e.custom(ev, id)
	}
	if err := e.out(id, ev); err != nil {
		return err
	}
	if ev.Type == runevent.ToolCallStart {
		// Once written, or replayed silently to a client that holds it:
		// no progress precedes the call it names.
		e.prog.open(ev.ToolName, ev.ToolCallID)
	}
	return nil
}

// open names the round's assistant message on its first stream.
func (e *encoder) open(msg string) {
	if e.msg == "" {
		e.msg = msg
	}
}

// settle forgets the round's message once its last stream closed, as the
// old encoder did at the round end.
func (e *encoder) settle() {
	if !e.text && e.reasoning == "" && len(e.calls) == 0 {
		e.msg, e.called = "", false
	}
}

// heldEvent is an event written later under the id it came with.
type heldEvent struct {
	id int64
	ev runevent.Event
}

// flush writes the held TEXT_MESSAGE_END: under its id when the stream
// goes on, as the old round end did; without one when the run ended
// incomplete, as the old terminal closes did (a stop, a length cut).
// Held only for a round without calls, which can end the run; holding a
// round with calls would keep its text open through the calls' run.
func (e *encoder) flush(goesOn bool) error {
	h := e.held
	if h == nil {
		return nil
	}
	e.held = nil
	if !goesOn {
		h.id = noID
	}
	return e.write(h.id, h.ev)
}

func (e *encoder) out(id int64, ev any) error {
	if e.silent {
		return nil
	}
	return e.write(id, ev)
}
