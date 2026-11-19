package scenario

import (
	"net/http"
	"strconv"

	"github.com/mochyai/difftest/fakeup"
)

// InboxLong is S21 (the long run of S7): five messages are queued while a
// run's first model call is held, the second is withdrawn (withdrawing it
// again answers the same), the fourth is sent now, the fifth waits for the
// run's end. The next call reads the first, third and fourth in one
// delivery, in queue order; the fifth wakes a run of its own after the
// run's last call. The snapshots of the inbox, the delivered frames and the
// order the model reads the queued messages in are the record.
func InboxLong() Scenario {
	inbox := "/v1/sessions/{{session}}/inbox"
	queue := func(n int, text string) Step {
		return HTTP{Name: "queue " + text, Proc: "A", Method: http.MethodPost, Path: inbox,
			Body: userMessage(text), Save: map[string]string{"i" + strconv.Itoa(n): "id"}}
	}
	at := func(id string) string { return inbox + "/{{" + id + "}}" }
	return Scenario{
		Name:   "s21-inbox-long",
		Assets: []string{"CONV-C2-3", "code:inbox#72", "D-inbox-3", "03-business-tests-inbox row 23", "03-business-tests-inbox row 34"},
		Upstream: map[string][]fakeup.Reply{
			"inbox": append([]fakeup.Reply{
				{Calls: useMachine().Calls, Gate: "g21"},
				text("last call of the run"),
			}, spare(3)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", Machines: true},
			StartComputer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: chat("run-s21", "long run "+fakeup.Marker("inbox"), true)},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId", "thread": "threadId"}},
			WaitGate{Gate: "g21", Timeout: 20 * sec},
			queue(1, "first queued"),
			queue(2, "second queued"),
			queue(3, "third queued"),
			queue(4, "fourth queued"),
			queue(5, "fifth queued"),
			HTTP{Name: "withdraw second", Proc: "A", Method: http.MethodDelete, Path: at("i2")},
			HTTP{Name: "withdraw second again", Proc: "A", Method: http.MethodDelete, Path: at("i2")},
			HTTP{Name: "send fourth now", Proc: "A", Method: http.MethodPatch, Path: at("i4"), Body: map[string]any{"deliver": "now"}},
			HTTP{Name: "fifth at run end", Proc: "A", Method: http.MethodPatch, Path: at("i5"), Body: map[string]any{"deliver": "run_end"}},
			get("inbox while busy", "A", inbox),
			ReleaseGate{Gate: "g21"},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			Poll{Name: "fifth delivered", Proc: "A", Path: inbox, Field: "items[id={{i5}}].status", Want: "delivered", Timeout: 30 * sec},
			WaitUpstream{Lane: "inbox", N: 3, Timeout: 30 * sec},
			Poll{Name: "run over", Proc: "A", Path: "/v1/sessions/activity", Field: activityOf("session", "running"), Want: false, Timeout: 30 * sec},
			get("inbox after", "A", inbox),
		},
	}
}
