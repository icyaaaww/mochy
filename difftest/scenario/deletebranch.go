package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// branchChat is a chat-mode body that continues the tree saved as
// {{thread}} after the message saved as parent.
func branchChat(run, text, parent string) map[string]any {
	body := plainChat(run, text)
	body["threadId"] = "{{thread}}"
	body["branchParentMessageId"] = JSON(parent)
	return body
}

// DeleteBranch is S11: two branches grow from one reply; the one deleted
// while it runs is cancelled alone, a second delete and a read of it are
// 404, and deleting the other leaves the first branch's line.
func DeleteBranch() Scenario {
	list := "/v1/sessions/activity"
	return Scenario{
		Name: "s11-delete-branch",
		Assets: []string{"code:execution#81", "code:conversation#44", "code:conversation#48", "commits-2#50",
			"03-business-tests-conversation row 15", "03-business-tests-conversation row 16",
			"03-business-tests-conversation row 24", "03-business-tests-conversation row 44"},
		Upstream: map[string][]fakeup.Reply{
			"del":    append([]fakeup.Reply{text("root answer")}, spare(2)...),
			"kept":   append([]fakeup.Reply{{Text: "kept answer", Gate: "g11kept"}}, spare(2)...),
			"doomed": append([]fakeup.Reply{{Text: "doomed answer", Gate: "g11doomed"}}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s11", "Draft the release notes "+fakeup.Marker("del"))},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec,
				Save: map[string]string{"session": "sessionId", "thread": "threadId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			HTTP{Name: "history", Proc: "A", Method: http.MethodGet, Path: "/v1/sessions/{{session}}",
				Save: map[string]string{"user": "messages.0.id", "reply": "messages.1.id"}},
			OpenSSE{Stream: "kept", Proc: "A", Path: "/v1/chat", Body: branchChat("run-s11-kept", "keep this "+fakeup.Marker("kept"), "reply")},
			WaitFor{Stream: "kept", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"kept": "sessionId"}},
			WaitGate{Gate: "g11kept", Timeout: 20 * sec},
			OpenSSE{Stream: "doomed", Proc: "A", Path: "/v1/chat", Body: branchChat("run-s11-doomed", "drop this "+fakeup.Marker("doomed"), "reply")},
			WaitFor{Stream: "doomed", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"doomed": "sessionId"}},
			WaitGate{Gate: "g11doomed", Timeout: 20 * sec},
			Poll{Name: "kept running", Proc: "A", Path: list, Field: activityOf("kept", "running"), Want: true, Timeout: 20 * sec},
			Poll{Name: "both running", Proc: "A", Path: list, Field: activityOf("doomed", "running"), Want: true, Timeout: 20 * sec},
			HTTP{Name: "delete doomed", Proc: "A", Method: http.MethodDelete, Path: "/v1/sessions/{{doomed}}"},
			WaitStreamEnd{Stream: "doomed", Timeout: 30 * sec},
			ReleaseGate{Gate: "g11doomed"},
			ReleaseGate{Gate: "g11kept"},
			WaitStreamEnd{Stream: "kept", Timeout: 30 * sec},
			Poll{Name: "kept done", Proc: "A", Path: list, Field: activityOf("kept", "running"), Want: false, Timeout: 20 * sec},
			Poll{Name: "doomed gone", Proc: "A", Path: list, Field: activityOf("doomed", "session_id"), Absent: true, Timeout: 20 * sec},
			HTTP{Name: "delete doomed again", Proc: "A", Method: http.MethodDelete, Path: "/v1/sessions/{{doomed}}"},
			get("read doomed", "A", "/v1/sessions/{{doomed}}"),
			HTTP{Name: "delete kept", Proc: "A", Method: http.MethodDelete, Path: "/v1/sessions/{{kept}}"},
			Poll{Name: "kept gone", Proc: "A", Path: list, Field: activityOf("kept", "session_id"), Absent: true, Timeout: 20 * sec},
			get("root history", "A", "/v1/sessions/{{session}}"),
		},
	}
}
