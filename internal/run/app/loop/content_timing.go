package loop

import (
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/runevent"
)

func substantive(e runevent.Event) bool {
	switch e.Type {
	case runevent.TextMessageContent, runevent.ReasoningMessageContent:
		return e.Delta != ""
	case runevent.ToolCallStart:
		return true
	case runevent.Custom:
		return e.Name == runevent.ImageContentName
	}
	return false
}

// recordContent is shared by live production and recovery from durable events.
func recordContent(t *wire.ContentTiming, e runevent.Event) {
	if e.ContentAt == 0 || !substantive(e) {
		return
	}
	if e.Type == runevent.ToolCallStart {
		if t.Tools == nil {
			t.Tools = map[string]wire.ContentSpan{}
		}
		if _, exists := t.Tools[e.ToolCallID]; !exists {
			t.Tools[e.ToolCallID] = wire.ContentSpan{Start: e.ContentAt, End: e.ContentAt, Previous: e.PreviousContentAt}
		}
		return
	}
	if t.Body.Start == 0 {
		t.Body.Start = e.ContentAt
		t.Body.Previous = e.PreviousContentAt
	}
	t.Body.End = e.ContentAt
}
