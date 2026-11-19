package loop

import (
	"github.com/mochyai/mochy/internal/agui"
	"github.com/mochyai/mochy/internal/msg/wire"
)

func substantive(e agui.Event) bool {
	switch e.Type {
	case agui.TextMessageContent, agui.ReasoningMessageContent:
		return e.Delta != ""
	case agui.ToolCallStart:
		return true
	case agui.Custom:
		return e.Name == ImageContentName
	}
	return false
}

// recordContent is shared by live production and recovery from durable events.
func recordContent(t *wire.ContentTiming, e agui.Event) {
	if e.ContentAt == 0 || !substantive(e) {
		return
	}
	if e.Type == agui.ToolCallStart {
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
