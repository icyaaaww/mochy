package agui

import "encoding/json"

func NewRunStarted(thread, run string) Event {
	return Event{Type: RunStarted, ThreadID: thread, RunID: run, ProtocolVersion: AGUIVersion}
}

func NewRunFinished(thread, run string) Event {
	return Event{Type: RunFinished, ThreadID: thread, RunID: run}
}

func NewRunError(kind FailureKind, message string) Event {
	return Event{Type: RunError, Code: kind, Message: message}
}

func NewStepStarted(name string) Event { return Event{Type: StepStarted, StepName: name} }

func NewStepFinished(name string) Event { return Event{Type: StepFinished, StepName: name} }

func NewTextMessageStart(message string) Event {
	return Event{Type: TextMessageStart, MessageID: message, Role: "assistant"}
}

func NewTextMessageContent(message, delta string) Event {
	return Event{Type: TextMessageContent, MessageID: message, Delta: delta}
}

func NewTextMessageEnd(message string) Event {
	return Event{Type: TextMessageEnd, MessageID: message}
}

// NewReasoningStart opens the reasoning of the assistant message.
func NewReasoningStart(message string) Event {
	return Event{Type: ReasoningStart, MessageID: message}
}

func NewReasoningMessageStart(reasoning string) Event {
	return Event{Type: ReasoningMessageStart, MessageID: reasoning, Role: "reasoning"}
}

func NewReasoningMessageContent(reasoning, delta string) Event {
	return Event{Type: ReasoningMessageContent, MessageID: reasoning, Delta: delta}
}

func NewReasoningMessageEnd(reasoning string) Event {
	return Event{Type: ReasoningMessageEnd, MessageID: reasoning}
}

func NewReasoningEnd(message string) Event {
	return Event{Type: ReasoningEnd, MessageID: message}
}

func NewToolCallStart(call, name, parent string) Event {
	return Event{Type: ToolCallStart, ToolCallID: call, ToolName: name, ParentID: parent}
}

func NewToolCallArgs(call, delta string) Event {
	return Event{Type: ToolCallArgs, ToolCallID: call, Delta: delta}
}

func NewToolCallEnd(call string) Event { return Event{Type: ToolCallEnd, ToolCallID: call} }

// NewToolCallResult carries a tool result; message is the id of the tool
// message that holds it.
func NewToolCallResult(message, call, content string) Event {
	return Event{Type: ToolCallResult, MessageID: message, ToolCallID: call, Content: content, Role: "tool"}
}

// NewActivitySnapshot replaces activity message's content, of type kind.
// content must encode to JSON.
func NewActivitySnapshot(message, kind string, content any) (Event, error) {
	v, err := json.Marshal(content)
	if err != nil {
		return Event{}, err
	}
	return Event{Type: ActivitySnapshot, MessageID: message, ActivityType: kind, Replace: true, Value: v}, nil
}

// NewCustom wraps an application event. value must encode to JSON; nil
// encodes as {} because AG-UI requires the field.
func NewCustom(name string, value any) (Event, error) {
	e := Event{Type: Custom, Name: name, Value: json.RawMessage(`{}`)}
	if value == nil {
		return e, nil
	}
	v, err := json.Marshal(value)
	if err != nil {
		return Event{}, err
	}
	e.Value = v
	return e, nil
}
