package scenario

import (
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// SendNowEarly is S1 (memory-2#26 F6; suite_weak.py w7): one round runs a
// foreground Agent (slow kid lane) and exec_command 'sleep 60' yielding at
// 30s on the computer; 50ms after TOOL_CALL_END a queued message is sent
// now. At 5c7889d F6 no longer reproduces on a computer: both tools move to
// the background and the message is answered at once, which is the intended
// behaviour, so the scenario is not marked as an old known bug.
func SendNowEarly() Scenario { return sendNow("s1-send-now-early", 50*time.Millisecond) }

// SendNowControl is S1 at 300ms, the control the early variant differs from.
func SendNowControl() Scenario { return sendNow("s1-send-now-control", 300*time.Millisecond) }

func sendNow(name string, delay time.Duration) Scenario {
	kid := "slow kid " + fakeup.Marker("kid")
	return Scenario{
		Name:   name,
		Assets: []string{"memory-2#26"},
		Upstream: map[string][]fakeup.Reply{
			"main": append([]fakeup.Reply{
				useMachine(),
				{Calls: []fakeup.Call{
					call("Agent", map[string]any{"description": "slow", "prompt": kid}),
					call("exec_command", map[string]any{"cmd": "sleep 60", "yield_time_ms": 30000}),
				}},
				text("parent answered"),
			}, spare(4)...),
			"kid": {{Text: "kid done", Delay: 40 * sec}},
			"now": append([]fakeup.Reply{text("now handled")}, spare(4)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true},
			StartComputer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat("run-s1", "w7 "+fakeup.Marker("main"), true)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			// The second TOOL_CALL_END is the Agent call's: the first is use_environment's.
			WaitFor{Stream: "chat", Type: "TOOL_CALL_END", N: 2, Timeout: 20 * sec},
			Sleep{For: delay},
			HTTP{Name: "queue", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/inbox",
				Body: userMessage("now " + fakeup.Marker("now")), Save: map[string]string{"item": "id"}},
			HTTP{Name: "send now", Proc: "A", Method: http.MethodPatch, Path: "/v1/sessions/{{session}}/inbox/{{item}}",
				Body: map[string]any{"deliver": "now"}},
			WaitStreamEnd{Stream: "chat", Timeout: 50 * sec},
			WaitUpstream{Lane: "now", N: 1, Timeout: 5 * sec},
			get("inbox after", "A", "/v1/sessions/{{session}}/inbox"),
			Probe{Name: "executions", SQL: `SELECT e.tool, e.delivery, t.status FROM executions e JOIN tasks t ON t.id = e.task_id ORDER BY e.tool`},
			Probe{Name: "inbox", SQL: `SELECT kind, status FROM session_inbox ORDER BY id`},
		},
	}
}
