package sse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/mochyai/mochy/internal/agui"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	ldomain "github.com/mochyai/mochy/internal/run/domain/loop"
)

// Native stream CUSTOM event names emitted by run/sse.
const (
	ReplayEndName    = "replay_end"
	RoundDiscardName = "round_discard"
	toolProgressName = "tool_progress"
	toolOutputName   = "tool_output"
)

// errUndecodable: a stored chunk does not decode; stream ends with RUN_ERROR.
var errUndecodable = errors.New("run/sse: undecodable chunk")

// errRestarted: Follow restarted from zero because the cursor turned invalid mid-stream.
var errRestarted = errors.New("run/sse: cursor invalidated")

type emitFn func(id string, ev any) error

type heldEvent struct {
	id string
	ev agui.Event
}

type encoder struct {
	write  emitFn
	silent bool
	sign   func(key string) (string, error)
	prog   *progress

	asked  []agui.AskUserQuestion
	called bool
	held   *heldEvent

	seen      bool
	gen       int64
	msg       string
	reasoning string
	text      bool
	calls     []string
}

func (h *handler) streamRun(
	ctx context.Context,
	out *writer,
	p kernel.Principal,
	execID kernel.ExecID,
	meta startedMeta,
	plan Plan,
	follow func(context.Context, kernel.Cursor) iter.Seq2[execapp.FollowItem, error],
) error {
	e := &encoder{
		write: out.event,
		prog:  newProgress(ctx, h.exec, p, execID, out.event, h.log),
	}
	defer e.prog.stop()
	if h.files != nil {
		e.sign = func(key string) (string, error) {
			s, err := h.files.Sign(ctx, p.Owner, key)
			return s.URL, err
		}
	}
	pending := plan.Resumed
	marker := func(seq int64) error {
		if !pending || seq < plan.LiveSeq {
			return nil
		}
		pending = false
		if err := e.flush(true); err != nil {
			return err
		}
		return out.event("", agui.Event{Type: agui.Custom, Name: ReplayEndName})
	}
	if err := marker(plan.ShowFrom - 1); err != nil {
		return err
	}
	for it, err := range follow(ctx, plan.Cursor) {
		if err != nil {
			return err
		}
		if it.Chunk == nil {
			return errRestarted
		}
		c := *it.Chunk
		if e.seen && c.Kind == execdomain.ChunkGenStart && c.Gen > e.gen && c.Seq < plan.ShowFrom {
			return errRestarted
		}
		e.silent = c.Seq < plan.ShowFrom
		id := FormatCursor(kernel.Cursor{Gen: c.Gen, Offset: c.Seq})
		if c.Kind == execdomain.ChunkSeal {
			if err := e.flush(c.Outcome.Status == execdomain.Completed); err != nil {
				return err
			}
			if err := marker(c.Seq); err != nil {
				return err
			}
			e.prog.stop()
			if err := e.closeAll(); err != nil {
				return err
			}
			return out.event(id, Terminal(c.Outcome, meta.Thread, meta.Run))
		}
		if err := e.chunk(c, id); errors.Is(err, errUndecodable) {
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

func (e *encoder) chunk(c execdomain.Chunk, id string) error {
	if err := e.flush(true); err != nil {
		return err
	}
	first := !e.seen
	if first {
		e.seen, e.gen = true, c.Gen
	}
	switch c.Kind {
	case execdomain.ChunkGenStart:
		restarting := !first && c.Gen > e.gen
		if c.Kept != "" {
			keptID := id
			// PreservedRound resets open message/tool state, so restart emits
			// follow-up frames only when pending questions remain.
			if restarting && len(e.asked) > 0 {
				keptID = ""
			}
			if err := e.event(agui.PreservedRound(c.Round, string(c.Kept)), keptID); err != nil {
				return err
			}
		}
		if !restarting {
			return nil
		}
		e.gen = c.Gen
		return e.restart(id)
	case execdomain.ChunkRound:
		e.msg = ""
	case execdomain.ChunkData:
		return e.data(c.Payload, id)
	}
	return nil
}

func (e *encoder) data(payload []byte, id string) error {
	var ev agui.Event
	if err := json.Unmarshal(payload, &ev); err != nil {
		return fmt.Errorf("%w: payload: %w", errUndecodable, err)
	}
	return e.event(ev, id)
}

func (e *encoder) event(ev agui.Event, id string) error {
	switch ev.Type {
	case agui.ReasoningStart:
		e.open(ev.MessageID)
	case agui.ReasoningMessageStart:
		e.reasoning = ev.MessageID
	case agui.ReasoningMessageEnd, agui.ReasoningEnd:
		e.reasoning = ""
	case agui.TextMessageStart:
		e.open(ev.MessageID)
		e.text = true
	case agui.TextMessageEnd:
		hold := !e.called && !e.silent
		e.text = false
		e.settle()
		if hold {
			e.held = &heldEvent{id: id, ev: ev}
			return nil
		}
	case agui.ToolCallStart:
		e.called = true
		e.open(ev.ParentID)
		if !slices.Contains(e.calls, ev.ToolCallID) {
			e.calls = append(e.calls, ev.ToolCallID)
		}
	case agui.ToolCallEnd:
		e.calls = slices.DeleteFunc(e.calls, func(c string) bool { return c == ev.ToolCallID })
		e.settle()
	case agui.ToolCallResult:
		e.settleAsk(ev.ToolCallID)
		e.prog.settle(ev.ToolCallID)
		if slices.Contains(e.calls, ev.ToolCallID) {
			// Omit id on the synthetic close so a disconnect before the
			// TOOL_CALL_RESULT frame cannot advance the client's cursor past it.
			if err := e.out("", agui.NewToolCallEnd(ev.ToolCallID)); err != nil {
				return err
			}
			e.calls = slices.DeleteFunc(e.calls, func(c string) bool { return c == ev.ToolCallID })
		}
	case agui.Custom:
		return e.custom(ev, id)
	}
	if err := e.out(id, ev); err != nil {
		return err
	}
	if ev.Type == agui.ToolCallStart {
		e.prog.open(ev.ToolName, ev.ToolCallID)
	}
	return nil
}

func (e *encoder) custom(ev agui.Event, id string) error {
	ev, ok, err := e.signCustom(ev)
	if err != nil || !ok {
		return err
	}
	switch ev.Name {
	case toolProgressName, toolOutputName:
		return nil
	case agui.RoundResetName:
		var reset struct {
			MessageID string `json:"message_id"`
			Preserved bool   `json:"preserved"`
		}
		if err := json.Unmarshal(ev.Value, &reset); err != nil {
			return fmt.Errorf("%w: round reset: %w", errUndecodable, err)
		}
		if reset.Preserved {
			err := e.customOut(id, RoundDiscardName, reset)
			e.reset()
			return err
		}
		if e.msg == "" && !e.busy() {
			return nil
		}
		return e.discard(id)
	case agui.InboxDeliveredName:
		var v agui.InboxEntry
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		return e.customOut(id, ev.Name, e.signInboxEntry(v))
	case agui.InboxWithdrawnName:
		var vs []agui.InboxEntry
		if err := json.Unmarshal(ev.Value, &vs); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		out := make([]agui.InboxEntry, len(vs))
		for i, v := range vs {
			out[i] = e.signInboxEntry(v)
		}
		return e.customOut(id, ev.Name, out)
	case agui.MessageUsageName:
		var v agui.MessageUsage
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		return e.customOut(id, ev.Name, v)
	case agui.AskUserQuestionName:
		var v agui.AskUserQuestion
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		e.settleAsk(v.ToolCallID)
		if v.Status == agui.QuestionPending {
			e.asked = append(e.asked, v)
		}
	}
	return e.out(id, ev)
}

func (e *encoder) open(msgID string) {
	if e.msg == "" {
		e.msg = msgID
	}
}

func (e *encoder) settle() {
	if !e.text && e.reasoning == "" && len(e.calls) == 0 {
		e.msg, e.called = "", false
	}
}

func (e *encoder) busy() bool {
	return e.text || e.reasoning != "" || len(e.calls) > 0
}

func (e *encoder) settleAsk(call string) {
	e.asked = slices.DeleteFunc(e.asked, func(q agui.AskUserQuestion) bool { return q.ToolCallID == call })
}

func (e *encoder) restart(id string) error {
	if e.msg != "" || e.busy() {
		discardID := id
		if len(e.asked) > 0 {
			discardID = ""
		}
		if err := e.discard(discardID); err != nil {
			return err
		}
	}
	e.reset()
	for i, q := range e.asked {
		q.ExpiresInMS, q.TimeoutMS = nil, 0
		evID := ""
		if i == len(e.asked)-1 {
			evID = id
		}
		if err := e.customOut(evID, agui.AskUserQuestionName, q); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) discard(id string) error {
	err := e.customOut(id, RoundDiscardName, map[string]string{"message_id": e.msg})
	e.reset()
	return err
}

func (e *encoder) reset() {
	e.msg, e.reasoning, e.text, e.calls, e.called = "", "", false, nil, false
}

func (e *encoder) flush(goesOn bool) error {
	h := e.held
	if h == nil {
		return nil
	}
	e.held = nil
	if !goesOn {
		h.id = ""
	}
	return e.write(h.id, h.ev)
}

func (e *encoder) closeAll() error {
	var evs []agui.Event
	if e.reasoning != "" {
		evs = append(evs, agui.NewReasoningMessageEnd(e.reasoning), agui.NewReasoningEnd(e.msg))
	}
	calls := slices.Clone(e.calls)
	slices.Sort(calls)
	for _, c := range calls {
		evs = append(evs, agui.NewToolCallEnd(c))
	}
	if e.text {
		evs = append(evs, agui.NewTextMessageEnd(e.msg))
	}
	e.reset()
	for _, ev := range evs {
		if err := e.out("", ev); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) undecodable(out *writer, err error) error {
	e.silent = false
	e.prog.stop()
	if cerr := e.closeAll(); cerr != nil {
		return cerr
	}
	return out.event("", agui.NewRunError(agui.FailureInternal, ldomain.FailureText(agui.FailureInternal, "", err.Error())))
}

func (e *encoder) customOut(id, name string, v any) error {
	ev, err := agui.NewCustom(name, v)
	if err != nil {
		return err
	}
	return e.out(id, ev)
}

func (e *encoder) out(id string, ev any) error {
	if e.silent {
		return nil
	}
	return e.write(id, ev)
}
