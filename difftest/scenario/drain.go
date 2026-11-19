package scenario

import (
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// SendDuringDrain is S3 (memory-2#26 last bullet; RECHECK R-F1): server A
// runs a round whose model call is gated, A gets SIGTERM, a new chat and a
// queued message arrive during the drain, the gate is released, A exits and
// B starts on the same database. The record shows the status codes, whether
// any RUN_ERROR internal_error appears, and how many times each message was
// answered.
func SendDuringDrain() Scenario {
	return Scenario{
		Name:   "s3-send-during-drain",
		Assets: []string{"memory-2#26"},
		Upstream: map[string][]fakeup.Reply{
			"main":   {{Text: "first answered", Gate: "g1"}},
			"second": {text("second answered")},
			"queued": {text("queued answered")},
		},
		Steps: []Step{
			StartServer{Proc: "A", ShutdownBudget: 20 * sec},
			OpenSSE{Stream: "first", Proc: "A", Path: "/v1/chat", Body: chat("run-s3-first", "first "+fakeup.Marker("main"), false)},
			WaitFor{Stream: "first", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitGate{Gate: "g1", Timeout: 20 * sec},
			Signal{Proc: "A"},
			Sleep{For: 500 * time.Millisecond},
			OpenSSE{Stream: "second", Proc: "A", Path: "/v1/chat", Body: chat("run-s3-second", "second "+fakeup.Marker("second"), false)},
			WaitStreamEnd{Stream: "second", Timeout: 5 * sec},
			HTTP{Name: "queue during drain", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/inbox",
				Body: userMessage("queued " + fakeup.Marker("queued"))},
			ReleaseGate{Gate: "g1"},
			// The old server exits without draining its HTTP handlers, so
			// whether RUN_FINISHED reaches the client before the exit is a
			// race; the record stops at the answer's last text frame.
			WaitFor{Stream: "first", Type: "TEXT_MESSAGE_END", Timeout: 30 * sec},
			CloseStream{Stream: "first", Through: "TEXT_MESSAGE_END"},
			WaitExit{Proc: "A", Timeout: 30 * sec},
			StartServer{Proc: "B", ShutdownBudget: 20 * sec},
			WaitUpstream{Lane: "queued", N: 1, Timeout: 20 * sec},
			Sleep{For: 3 * sec},
			get("session on B", "B", "/v1/sessions/{{session}}"),
			get("inbox on B", "B", "/v1/sessions/{{session}}/inbox"),
			Probe{Name: "inbox", SQL: `SELECT kind, status FROM session_inbox ORDER BY id`},
			Probe{Name: "runs", SQL: `SELECT kind, status FROM tasks ORDER BY created_at`},
		},
	}
}
