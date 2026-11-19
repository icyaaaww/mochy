package scenario

import (
	"github.com/mochyai/difftest/fakeup"
)

// ComputerSession is S23: the tools a mounted computer runs, in the order a
// person works through one: a foreground command, a file created by Edit,
// Grep over it, then a background command read with write_stdin and stopped
// with TaskStop. The computer runs behind the harness proxy, so every step
// is the real client's.
func ComputerSession() Scenario {
	note := "{{workdir}}/note.txt"
	return Scenario{
		Name:   "s23-computer-session",
		Assets: []string{"MACH-C2-6", "D-s12-7"},
		Upstream: map[string][]fakeup.Reply{
			"computer": append([]fakeup.Reply{
				useMachine(),
				{Calls: []fakeup.Call{call("exec_command", map[string]any{
					"cmd": "ls", "shell": "/bin/sh", "workdir": "{{workdir}}"})}},
				{Calls: []fakeup.Call{call("Edit", map[string]any{
					"file_path": note, "old_string": "", "new_string": "hello from the computer\n"})}},
				{Calls: []fakeup.Call{call("Grep", map[string]any{"pattern": "hello", "path": "{{workdir}}"})}},
				{Calls: []fakeup.Call{call("exec_command", map[string]any{
					"cmd": "echo $$ > sleep.pid; sleep 30", "shell": "/bin/sh", "tty": true, "yield_time_ms": 2000})}},
				// The next two calls address the session the background
				// result names, as a model reads it from that result.
				{Calls: []fakeup.Call{call("write_stdin", map[string]any{
					"session_id": "{{last_session}}", "chars": "hi\n", "yield_time_ms": 500})}},
				{Calls: []fakeup.Call{call("TaskStop", map[string]any{"task_id": "{{last_session}}"})}},
				text("computer session done"),
			}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true},
			StartComputer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat("run-s23", "go "+fakeup.Marker("computer"), true)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			WaitUpstream{Lane: "computer", N: 8, Timeout: 30 * sec},
			Check{Name: "command stopped", What: CheckAlive, Arg: "sleep.pid", Want: false, Timeout: 10 * sec},
			Probe{Name: "executions", SQL: `SELECT e.tool, t.status FROM executions e JOIN tasks t ON t.id = e.task_id ORDER BY e.tool`},
		},
	}
}
