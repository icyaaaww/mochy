package scenario

import (
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// QueueWhileBusy is S7: a message queued while round 1's TodoWrite reply is
// held reaches the next model call after the tool result, and the stream
// reports it delivered.
func QueueWhileBusy() Scenario {
	todos := map[string]any{"todos": []any{map[string]any{"content": "Write tests", "activeForm": "Writing tests", "status": "in_progress"}}}
	todo := call("TodoWrite", todos)
	return Scenario{
		Name:   "s7-queue-while-busy",
		Assets: []string{"code:inbox#72", "D-inbox-3", "03-business-tests-inbox row 23", "03-business-tests-inbox row 34"},
		Upstream: map[string][]fakeup.Reply{
			"main": append([]fakeup.Reply{
				{Calls: []fakeup.Call{todo}, Gate: "g7"},
				text("done with queue"),
			}, spare(3)...),
		},
		Steps: []Step{
			// The old server registers the runner tool group (which holds
			// TodoWrite) only when computers are enabled; none is paired.
			StartServer{Proc: "A", Machines: true},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s7", "plan "+fakeup.Marker("main"), "runner")},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitGate{Gate: "g7", Timeout: 20 * sec},
			HTTP{Name: "queue", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/inbox",
				Body: userMessage("also check the docs")},
			ReleaseGate{Gate: "g7"},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			WaitUpstream{Lane: "main", N: 2, Timeout: 5 * sec},
			get("inbox after", "A", "/v1/sessions/{{session}}/inbox"),
		},
	}
}

// askCall is AskUserQuestion with the old arguments: a single choice and a
// multiple choice question, the shape a run sends.
func askCall() fakeup.Call {
	return call("AskUserQuestion", map[string]any{"questions": []any{
		map[string]any{"question": "Which DB?", "header": "Database", "multiSelect": false, "options": []any{
			map[string]any{"label": "Postgres", "description": "Relational, open source"},
			map[string]any{"label": "MySQL", "description": "Relational, widely hosted"}}},
		map[string]any{"question": "Which features?", "header": "Features", "multiSelect": true, "options": []any{
			map[string]any{"label": "Auth", "description": "Sign-in and accounts"},
			map[string]any{"label": "Billing", "description": "Plans and invoices"}}},
	}})
}

// askAnswers answers askCall in both questions.
func askAnswers() map[string]any {
	return map[string]any{"answers": []any{
		map[string]any{"selected": []any{"Postgres"}},
		map[string]any{"selected": []any{"Auth", "Billing"}, "other": "Audit log"},
	}}
}

// AskAnswer is S8: AskUserQuestion with the old arguments, the pending
// list, a presence report, an answer, a second answer refused, and the
// result the next model call gets.
func AskAnswer() Scenario {
	questions := "/v1/sessions/{{session}}/questions"
	ask, answers := askCall(), askAnswers()
	return Scenario{
		Name: "s8-ask-answer",
		Assets: []string{"code:inbox#1", "code:inbox#5", "code:inbox#22", "code:inbox#23", "code:inbox#36", "memory-1#28",
			"03-business-tests-inbox row 19", "03-business-tests-inbox row 30"},
		Upstream: map[string][]fakeup.Reply{
			"main": append([]fakeup.Reply{{Calls: []fakeup.Call{ask}}, text("Postgres with auth and billing")}, spare(3)...),
		},
		Steps: []Step{
			StartServer{Proc: "A", AskTimeout: 600 * sec},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s8", "start "+fakeup.Marker("main"))},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitFor{Stream: "chat", Type: "CUSTOM", Name: "ask_user_question", Timeout: 20 * sec,
				Save: map[string]string{"call": "value.tool_call_id", "ask_status": "value.status"}},
			get("pending", "A", questions),
			// The asking attempt parks right after the pending frame and shows
			// no event for it. A presence report before the park re-shows the
			// question on that stream, one after it does not; the pause makes
			// the record the parked case.
			Sleep{For: 500 * time.Millisecond},
			HTTP{Name: "presence", Proc: "A", Method: http.MethodPost, Path: questions + "/{{call}}/presence",
				Body: map[string]any{"client": "difftest-tab", "watching": true, "seq": 1}},
			HTTP{Name: "answer", Proc: "A", Method: http.MethodPost, Path: questions + "/{{call}}/answer", Body: answers},
			HTTP{Name: "answer again", Proc: "A", Method: http.MethodPost, Path: questions + "/{{call}}/answer", Body: answers},
			WaitUpstream{Lane: "main", N: 2, Timeout: 20 * sec},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
		},
	}
}
