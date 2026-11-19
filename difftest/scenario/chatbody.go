package scenario

// plainChat is a chat-mode POST /v1/chat body for a new conversation (no
// threadId or sessionId).
func plainChat(run, text string) map[string]any {
	return map[string]any{"runId": run, "messages": []any{userMessage(text)},
		"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}
}

// inSession makes body the next message of the session saved as
// {{session}}.
func inSession(body map[string]any) map[string]any {
	body["sessionId"] = "{{session}}"
	return body
}

// agentChat is an agent-mode body for a new conversation offering the
// given tool groups and no computer.
func agentChat(run, text string, groups ...any) map[string]any {
	if groups == nil {
		groups = []any{}
	}
	return map[string]any{"runId": run, "messages": []any{userMessage(text)},
		"forwardedProps": map[string]any{"model": Model, "mode": "agent", "agent_config": map[string]any{"tools": groups}}}
}

// continueChat asks for the next model call on the session's history with
// no new user message.
func continueChat(run string) map[string]any {
	return map[string]any{"runId": run, "continue": true, "sessionId": "{{session}}", "messages": []any{},
		"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}
}
