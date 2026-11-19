package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// NoticeLastCall is S22: a background command's task notice lands while
// the run's last model call is held. That call answers without a tool
// call, so no model call of the run is left to deliver the notice: the
// run ends with it pending and a wake run of its own delivers it and
// calls the model once. The chat stream ends with the held answer.
func NoticeLastCall() Scenario {
	tasks := "/v1/sessions/{{session}}/tasks"
	return Scenario{
		Name:   "s22-notice-last-call",
		Assets: []string{"code:inbox#72", "D-al-3"},
		Upstream: map[string][]fakeup.Reply{
			"notice": append([]fakeup.Reply{
				useMachine(),
				{Calls: []fakeup.Call{call("exec_command", map[string]any{"cmd": sleeper, "shell": "/bin/sh", "yield_time_ms": 500})}},
				{Text: "last call of the run", Gate: "g22"},
			}, spare(3)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true},
			StartComputer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat("run-s22", "go "+fakeup.Marker("notice"), true)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId", "thread": "threadId"}},
			WaitGate{Gate: "g22", Timeout: 30 * sec},
			Poll{Name: "running", Proc: "A", Path: tasks, Field: "tasks[tool=exec_command].status", Want: "running",
				Timeout: 10 * sec, Save: map[string]string{"task": "tasks[tool=exec_command].id"}},
			HTTP{Name: "cancel", Proc: "A", Method: http.MethodPost, Path: tasks + "/{{task}}/cancel"},
			Poll{Name: "ended", Proc: "A", Path: tasks, Field: "tasks[id={{task}}].status", Want: "cancelled", Timeout: 20 * sec},
			ReleaseGate{Gate: "g22"},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			WaitUpstream{Lane: "notice", N: 4, Timeout: 30 * sec},
			Poll{Name: "run over", Proc: "A", Path: "/v1/sessions/activity", Field: activityOf("session", "running"), Want: false, Timeout: 30 * sec},
			Check{Name: "command stopped", What: CheckAlive, Arg: "sleep.pid", Want: false, Timeout: 10 * sec},
		},
	}
}
