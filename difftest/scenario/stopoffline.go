package scenario

import (
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// sleeper writes its pid and runs until killed (as in the old
// release_product_test.go).
const sleeper = `echo $$ > sleep.pid; while :; do sleep 1; done`

// StopOffline is S2 (code:tools#68; old
// TestStopWhileOfflineStopsTheCommandOnReconnect): a background command,
// the computer goes offline, the task is cancelled and ends, the command
// keeps running while offline, and once online it is killed and its spool
// removed.
func StopOffline() Scenario {
	tasks := "/v1/sessions/{{session}}/tasks"
	return Scenario{
		Name:   "s2-stop-offline",
		Assets: []string{"memory-2#26", "code:tools#68"},
		Upstream: map[string][]fakeup.Reply{
			"main": append([]fakeup.Reply{
				useMachine(),
				{Calls: []fakeup.Call{call("exec_command", map[string]any{"cmd": sleeper, "shell": "/bin/sh", "yield_time_ms": 500})}},
				text("started"),
			}, spare(4)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true},
			StartComputer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat("run-s2", "go "+fakeup.Marker("main"), true)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			Poll{Name: "running", Proc: "A", Path: tasks, Field: "tasks[tool=exec_command].status", Want: "running",
				Timeout: 10 * sec, Save: map[string]string{"task": "tasks[tool=exec_command].id"}},
			Check{Name: "one spool", What: CheckSpools, Want: 1, Timeout: 5 * sec},
			ComputerOffline{},
			Poll{Name: "offline", Proc: "A", Path: "/v1/machines", Field: "machines[id={{machine}}].online", Want: false, Timeout: 20 * sec},
			HTTP{Name: "cancel", Proc: "A", Method: http.MethodPost, Path: tasks + "/{{task}}/cancel"},
			Poll{Name: "ended", Proc: "A", Path: tasks, Field: "tasks[id={{task}}].status", Want: "cancelled", Timeout: 20 * sec},
			Sleep{For: 300 * time.Millisecond},
			Check{Name: "alive while offline", What: CheckAlive, Arg: "sleep.pid", Want: true},
			ComputerOnline{},
			Poll{Name: "online again", Proc: "A", Path: "/v1/machines", Field: "machines[id={{machine}}].online", Want: true, Timeout: 40 * sec},
			Check{Name: "command stopped", What: CheckAlive, Arg: "sleep.pid", Want: false, Timeout: 10 * sec},
			Check{Name: "spool removed", What: CheckSpools, Want: 0, Timeout: 10 * sec},
			Check{Name: "client forgot it", What: CheckLog, Arg: `msg="stopped a command the server gave up on" process={{task}}`, Want: true, Timeout: 10 * sec},
			Probe{Name: "executions", SQL: `SELECT e.tool, t.status FROM executions e JOIN tasks t ON t.id = e.task_id ORDER BY e.tool`},
		},
	}
}
