package stream

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/host/compat/kit"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

// Old CUSTOM names the compat stream writes.
const (
	ReplayEndName    = "replay_end"
	RoundDiscardName = "round_discard"
	// toolProgressName and toolOutputName are execution/app's
	// ProgressEvent and OutputEvent. The old run stream carried no
	// tool_output, and its tool_progress named the call (tool_call_id),
	// which the native one does not, so the old client could not place it; the
	// sub-agent rounds and the transfer progress it showed are read from
	// the calls' own streams instead (progress).
	toolProgressName = "tool_progress"
	toolOutputName   = "tool_output"
)

// inboxEntry is the old inbox_delivered value and inbox_withdrawn element:
// inbox_id is the item's seq, the message the old queued user message
// (kit.QueuedMessage), as GET inbox shows it.
type inboxEntry struct {
	ContentAt    int64        `json:"content_at,omitzero"`
	InboxID      int64        `json:"inbox_id"`
	Kind         string       `json:"kind"`
	MessageID    string       `json:"message_id,omitempty"`
	Message      *msg.Message `json:"message,omitempty"`
	SubmissionID string       `json:"submission_id,omitempty"`
}

// messageUsage is the old message_usage value: the usage in the shape
// history returns (kit.Usage).
type messageUsage struct {
	MessageID string    `json:"message_id"`
	Usage     kit.Usage `json:"usage"`
}

// oldEntry is e as the old stream showed it; only a delivered entry names
// the history message.
func (enc *encoder) oldEntry(e runevent.InboxEntry, delivered bool) (inboxEntry, error) {
	var m struct {
		Content string                     `json:"content"`
		Extra   map[string]json.RawMessage `json:"extra"`
	}
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return inboxEntry{}, fmt.Errorf("%w: inbox entry message: %w", errUndecodable, err)
	}
	var sign func(string) (string, error)
	if !enc.silent {
		sign = enc.sign
	}
	out := inboxEntry{ContentAt: e.ContentAt, InboxID: e.Seq, Kind: e.Kind, SubmissionID: kit.SubmissionOf(e.Key),
		Message: kit.QueuedMessageWithFiles(e.Seq, e.Kind, e.Key, m.Content, e.Files, delivered, sign)}
	for _, key := range []string{"_display", "_continues_run"} {
		if value, ok := m.Extra[key]; ok {
			out.Message.Extra[key] = value
		}
	}
	if delivered {
		out.MessageID = wire.InboxClientID(e.Seq)
	}
	return out, nil
}

func (e *encoder) custom(ev runevent.Event, id int64) error {
	ev, ok, err := e.signed(ev)
	if err != nil || !ok {
		return err
	}
	switch ev.Name {
	case toolProgressName, toolOutputName, runevent.CompactionStartedName, runevent.ContextNoticeName:
		return nil
	case runevent.RoundResetName:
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
	case runevent.RoundRemnantName:
		return e.roundRemnant(ev.Value, id)
	case runevent.InboxDeliveredName:
		var v runevent.InboxEntry
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		old, err := e.oldEntry(v, true)
		if err != nil {
			return err
		}
		return e.customOut(id, ev.Name, old)
	case runevent.InboxWithdrawnName:
		var vs []runevent.InboxEntry
		if err := json.Unmarshal(ev.Value, &vs); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		out := make([]inboxEntry, len(vs))
		for i, v := range vs {
			var err error
			if out[i], err = e.oldEntry(v, false); err != nil {
				return err
			}
		}
		return e.customOut(id, ev.Name, out)
	case runevent.MessageUsageName:
		var v runevent.MessageUsage
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		return e.customOut(id, ev.Name, messageUsage{MessageID: v.MessageID, Usage: kit.UsageOf(wire.TokenUsage(v.Usage))})
	case runevent.AskUserQuestionName:
		var v runevent.AskUserQuestion
		if err := json.Unmarshal(ev.Value, &v); err != nil {
			return fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
		}
		// The question id addresses the native answer route; the old
		// stream named a question by its call only.
		v.QuestionID = ""
		e.settleAsk(v.ToolCallID)
		if v.Status == runevent.QuestionPending {
			e.asked = append(e.asked, v)
		}
		return e.customOut(id, ev.Name, v)
	}
	return e.out(id, ev)
}

// settleAsk forgets the question of call once it is no longer pending.
func (e *encoder) settleAsk(call string) {
	e.asked = slices.DeleteFunc(e.asked, func(q runevent.AskUserQuestion) bool { return q.ToolCallID == call })
}

// restart is a new gen's GenStart, as the old stream showed it: an open
// round is withdrawn (round_discard naming its message); a committed one
// is not. Each question still pending is shown again, without the asking
// attempt's countdown, as the old relay showed it to the waiting run's
// readers once that attempt parked.
func (e *encoder) restart(id int64) error {
	if e.msg != "" || e.busy() {
		if err := e.discard(id); err != nil {
			return err
		}
	}
	e.reset()
	for _, q := range e.asked {
		q.ExpiresInMS, q.TimeoutMS = nil, 0
		if err := e.customOut(id, runevent.AskUserQuestionName, q); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) customOut(id int64, name string, v any) error {
	ev, err := runevent.NewCustom(name, v)
	if err != nil {
		return err
	}
	return e.out(id, ev)
}

// discard withdraws the open round: the client drops what it showed of the
// round's message, which is never ended.
func (e *encoder) discard(id int64) error {
	err := e.customOut(id, RoundDiscardName, map[string]string{"message_id": e.msg})
	e.reset()
	return err
}

func (e *encoder) reset() {
	e.msg, e.reasoning, e.text, e.calls, e.called = "", "", false, nil, false
}

// closeAll closes every open stream before a terminal event, in the old
// order: reasoning, each tool call by id, then the text message.
func (e *encoder) closeAll() error {
	var evs []runevent.Event
	if e.reasoning != "" {
		evs = append(evs, runevent.NewReasoningMessageEnd(e.reasoning), runevent.NewReasoningEnd(e.msg))
	}
	calls := slices.Clone(e.calls)
	slices.Sort(calls)
	for _, c := range calls {
		evs = append(evs, runevent.NewToolCallEnd(c))
	}
	if e.text {
		evs = append(evs, runevent.NewTextMessageEnd(e.msg))
	}
	e.reset()
	for _, ev := range evs {
		if err := e.out(noID, ev); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) roundRemnant(raw json.RawMessage, id int64) error {
	var rr runevent.RoundRemnant
	if err := json.Unmarshal(raw, &rr); err != nil {
		return fmt.Errorf("%w: round remnant: %w", errUndecodable, err)
	}
	if e.prog != nil {
		for _, cid := range rr.RemnantCallIDs {
			e.prog.settle(cid)
		}
		for _, c := range rr.KeepCalls {
			e.prog.open(c.Name, c.ID)
		}
	}
	if !e.silent {
		rr.KeepImages = shownRemnantImages(rr.KeepImages, e.sign)
		rr.RemnantImages = shownRemnantImages(rr.RemnantImages, e.sign)
	}

	frames, err := runevent.ExpandRemnantLegacy(rr, RoundDiscardName, runevent.ImageContentName,
		func(msgID string, u runevent.Usage) (runevent.Event, error) {
			return runevent.NewCustom(runevent.MessageUsageName, messageUsage{
				MessageID: msgID,
				Usage:     kit.UsageOf(wire.TokenUsage(u)),
			})
		})
	if err != nil {
		return err
	}
	for i, f := range frames {
		evID := int64(noID)
		if i == len(frames)-1 {
			evID = id
		}
		if err := e.out(evID, f); err != nil {
			return err
		}
	}
	e.reset()
	return nil
}
