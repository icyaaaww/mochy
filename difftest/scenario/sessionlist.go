package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// activityOf is the Field of a branch in GET /v1/sessions/activity.
func activityOf(session, field string) string {
	return "activities.{{thread}}.branches[session_id={{" + session + "}}]." + field
}

// SessionList is S10: the conversation list after a run (auto title, last
// message, responders, unread), the read receipts, a cancelled run, the
// read switch and its refusals, pinning, and the activity stream's
// snapshot and delta frames.
func SessionList() Scenario {
	running := activityOf("session", "running")
	read := "/v1/sessions/{{session}}/read"
	return Scenario{
		Name: "s10-session-list",
		Assets: []string{"code:conversation#12", "code:conversation#15", "code:conversation#16", "code:conversation#17",
			"code:conversation#22", "code:conversation#57", "code:conversation#23", "code:conversation#26",
			"code:conversation#36", "code:conversation#37", "memory-1#38",
			"03-business-tests-conversation row 9", "03-business-tests-conversation row 10",
			"03-business-tests-conversation row 11", "03-business-tests-conversation row 12",
			"03-business-tests-conversation row 13", "03-business-tests-conversation row 14",
			"03-business-tests-conversation row 29", "03-business-tests-conversation row 39",
			"03-business-tests-chat row 54"},
		Upstream: map[string][]fakeup.Reply{
			"list": append([]fakeup.Reply{text("first answer"), {Text: "never finished", Gate: "g10"}}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat",
				Body: plainChat("run-s10", "Summarize the quarterly report "+fakeup.Marker("list"))},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec,
				Save: map[string]string{"session": "sessionId", "thread": "threadId", "run": "runId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			Poll{Name: "after first run", Proc: "A", Path: "/v1/sessions/activity", Field: running, Want: false, Timeout: 20 * sec},
			// The old handler resolves this id as a branch (the frontend's
			// conversationId), not a tree.
			HTTP{Name: "read runs", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/read",
				Body: map[string]any{"run_ids": []any{"{{run}}"}}},
			get("after read", "A", "/v1/sessions/activity"),
			OpenSSE{Stream: "gated", Proc: "A", Path: "/v1/chat",
				Body: inSession(plainChat("run-s10-gated", "and the costs "+fakeup.Marker("list")))},
			Poll{Name: "gated running", Proc: "A", Path: "/v1/sessions/activity", Field: running, Want: true, Timeout: 20 * sec},
			WaitGate{Gate: "g10", Timeout: 20 * sec},
			HTTP{Name: "cancel", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/cancel"},
			ReleaseGate{Gate: "g10"},
			WaitStreamEnd{Stream: "gated", Timeout: 30 * sec},
			Poll{Name: "after cancel", Proc: "A", Path: "/v1/sessions/activity", Field: running, Want: false, Timeout: 20 * sec},
			HTTP{Name: "mark unread", Proc: "A", Method: http.MethodPut, Path: read, Body: map[string]any{"read": false}},
			HTTP{Name: "mark read", Proc: "A", Method: http.MethodPut, Path: read, Body: map[string]any{"read": true}},
			HTTP{Name: "read empty", Proc: "A", Method: http.MethodPut, Path: read, Body: map[string]any{}},
			HTTP{Name: "read null", Proc: "A", Method: http.MethodPut, Path: read, Body: map[string]any{"read": nil}},
			HTTP{Name: "read string", Proc: "A", Method: http.MethodPut, Path: read, Body: map[string]any{"read": "true"}},
			HTTP{Name: "pin", Proc: "A", Method: http.MethodPatch, Path: "/v1/sessions/{{session}}", Body: map[string]any{"pinned": true}},
			// The pin reaches the list through a trailing fact (D-tx-1), so
			// the snapshot is taken once the list shows it.
			Poll{Name: "pinned", Proc: "A", Path: "/v1/sessions/activity", Field: activityOf("session", "pinned"), Want: true, Timeout: 20 * sec},
			OpenSSE{Stream: "activity", Proc: "A", Path: "/v1/sessions/activity/events"},
			// Activity frames carry no type: the k-th frame is the k-th of type "".
			WaitFor{Stream: "activity", N: 1, Timeout: 20 * sec},
			HTTP{Name: "unpin", Proc: "A", Method: http.MethodPatch, Path: "/v1/sessions/{{session}}", Body: map[string]any{"pinned": false}},
			WaitFor{Stream: "activity", N: 2, Timeout: 20 * sec},
			CloseStream{Stream: "activity"},
		},
	}
}
