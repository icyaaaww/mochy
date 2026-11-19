package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// regenerateChat is the body fe useChat.ts:1780-1803 sends: the user
// message is repeated (the old API requires one) and not stored again.
func regenerateChat(run, thread, text string) map[string]any {
	return map[string]any{"threadId": thread, "sessionId": "{{session}}", "runId": run,
		"regenerate": true, "branchParentMessageId": JSON("user"),
		"messages":       []any{userMessage(text)},
		"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}
}

// Regenerate is S12: regenerating the reply calls the model on the history
// up to the user message, adds no user row, and gives the user message a
// second reply; a regenerate naming another tree is refused.
func Regenerate() Scenario {
	question := "Explain the cache layer " + fakeup.Marker("regen")
	return Scenario{
		Name: "s12-regenerate",
		Assets: []string{"code:chat#72", "code:conversation#63", "code:conversation#64", "commits-1#49",
			"03-business-tests-conversation row 19", "03-business-tests-conversation row 23"},
		Upstream: map[string][]fakeup.Reply{
			"regen": append([]fakeup.Reply{text("first take"), text("second take")}, spare(2)...),
			"other": append([]fakeup.Reply{text("other answer")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s12", question)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec,
				Save: map[string]string{"session": "sessionId", "thread": "threadId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			HTTP{Name: "history", Proc: "A", Method: http.MethodGet, Path: "/v1/sessions/{{session}}",
				Save: map[string]string{"user": "messages.0.id"}},
			OpenSSE{Stream: "regen", Proc: "A", Path: "/v1/chat", Body: regenerateChat("run-s12-regen", "{{thread}}", question)},
			WaitFor{Stream: "regen", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"newSession": "sessionId"}},
			WaitStreamEnd{Stream: "regen", Timeout: 30 * sec},
			get("regenerated", "A", "/v1/sessions/{{newSession}}"),
			get("leaf", "A", "/v1/sessions/{{session}}/leaf"),
			OpenSSE{Stream: "other", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s12-other", "Another topic "+fakeup.Marker("other"))},
			WaitFor{Stream: "other", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"otherThread": "threadId"}},
			WaitStreamEnd{Stream: "other", Timeout: 30 * sec},
			OpenSSE{Stream: "cross", Proc: "A", Path: "/v1/chat", Body: regenerateChat("run-s12-cross", "{{otherThread}}", question)},
			WaitStreamEnd{Stream: "cross", Timeout: 30 * sec},
		},
	}
}

// RootEditSwitch is S13: editing the first message starts a second root in
// the same tree; both root user messages show two options.
func RootEditSwitch() Scenario {
	return Scenario{
		Name: "s13-root-edit-switch",
		Assets: []string{"code:conversation#63", "code:conversation#64",
			"03-business-tests-conversation row 17", "03-business-tests-conversation row 18",
			"03-business-tests-conversation row 19", "03-business-tests-conversation row 45",
			"03-business-tests-conversation row 46"},
		Upstream: map[string][]fakeup.Reply{
			"root": append([]fakeup.Reply{text("big plan"), text("small plan")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "a", Proc: "A", Path: "/v1/chat",
				Body: plainChat("run-s13-a", "Plan the migration of the billing database "+fakeup.Marker("root"))},
			WaitFor{Stream: "a", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"a": "sessionId", "thread": "threadId"}},
			WaitStreamEnd{Stream: "a", Timeout: 30 * sec},
			// fe useChat.ts:1925-1940: an edit of a root message has no parent.
			OpenSSE{Stream: "b", Proc: "A", Path: "/v1/chat", Body: map[string]any{
				"threadId": "{{thread}}", "sessionId": "{{a}}", "runId": "run-s13-b", "branchFromRoot": true,
				"messages":       []any{userMessage("Plan a smaller step " + fakeup.Marker("root"))},
				"forwardedProps": map[string]any{"model": Model, "mode": "chat"}}},
			WaitFor{Stream: "b", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"b": "sessionId"}},
			WaitStreamEnd{Stream: "b", Timeout: 30 * sec},
			get("a", "A", "/v1/sessions/{{a}}"),
			get("b", "A", "/v1/sessions/{{b}}"),
			// The old handler resolves the tree from a branch id.
			get("tree", "A", "/v1/sessions/{{a}}/tree"),
			get("leaf of a", "A", "/v1/sessions/{{a}}/leaf"),
		},
	}
}
