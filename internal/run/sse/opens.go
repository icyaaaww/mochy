package sse

import (
	"slices"

	"github.com/mochyai/mochy/internal/runevent"
)

// opens is what a stream's events have opened and not closed, in the order
// they opened: the START of each text message, reasoning span, reasoning
// message, tool call and step. A profile 3 stream keeps AG-UI 1.0's rule
// that a connection opens what it continues and closes what it opened:
// a resumed stream restates the STARTs before it shows the rest (on a
// message the client holds, a START appends), and the stream closes what
// is open before it withdraws a round or ends.
type opens []runevent.Event

// closer is the END of each START.
var closer = map[runevent.EventType]runevent.EventType{
	runevent.TextMessageStart:      runevent.TextMessageEnd,
	runevent.ReasoningStart:        runevent.ReasoningEnd,
	runevent.ReasoningMessageStart: runevent.ReasoningMessageEnd,
	runevent.ToolCallStart:         runevent.ToolCallEnd,
	runevent.StepStarted:           runevent.StepFinished,
}

func (o *opens) observe(ev runevent.Event) {
	if _, ok := closer[ev.Type]; ok {
		*o = append(*o, ev)
		return
	}
	*o = slices.DeleteFunc(*o, func(s runevent.Event) bool { return closer[s.Type] == ev.Type && sameEntity(s, ev) })
}

func sameEntity(a, b runevent.Event) bool {
	return a.MessageID == b.MessageID && a.ToolCallID == b.ToolCallID && a.StepName == b.StepName
}

// ends closes everything open, last opened first.
func (o opens) ends() []runevent.Event {
	out := make([]runevent.Event, 0, len(o))
	for _, s := range slices.Backward(o) {
		out = append(out, runevent.Event{Type: closer[s.Type], MessageID: s.MessageID, ToolCallID: s.ToolCallID, StepName: s.StepName})
	}
	return out
}
