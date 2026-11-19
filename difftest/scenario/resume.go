package scenario

import "github.com/mochyai/difftest/fakeup"

// pastEnd is a store-numbered cursor past the head of the second run, which
// ended. Only such a cursor is not found (03-business-tests-chat rows 42,
// 58); an attempt-numbered one past the head is a lost cursor in the old system
// (resumeOffset cursor+1, then the stream is cut). The old store numbers
// the run's chunks 0-6 (the TodoWrite call, its result and the text); the new server
// also numbers its gen and round marks, so its head is further on, and the
// cursor is past both.
const pastEnd = "100"

// ResumeDropped is S9: the client drops the stream after the third text
// chunk, resumes from the last SSE id it saw (backlog, one replay_end, the
// live tail), resumes a second run from its round start (roundAfter), and
// asks for events past the end of a run that ended. The second run opens
// with a TodoWrite round, so its gated round is not its first and the round
// resume reports roundAfter.
func ResumeDropped() Scenario {
	events := "/v1/sessions/{{session}}/events"
	return Scenario{
		Name: "s9-resume-dropped",
		Assets: []string{"code:chat#13", "code:chat#15", "code:chat#16", "code:chat#22", "docs-3#12",
			"03-business-tests-chat row 13", "03-business-tests-chat row 14", "03-business-tests-chat row 15", "03-business-tests-chat row 52"},
		Upstream: map[string][]fakeup.Reply{
			// GateAt 3 holds before the 4th of 5 chunks: exactly three text
			// frames exist when the client drops.
			"main": {{Text: "one two three four five", Chunks: 5, Gate: "g9", GateAt: 3}},
			"round": {
				{Calls: []fakeup.Call{call("TodoWrite", map[string]any{"todos": []any{
					map[string]any{"content": "Reply", "activeForm": "Replying", "status": "in_progress"}}})}},
				{Text: "second round reply", Chunks: 3, Gate: "g9round", GateAt: 1},
			},
		},
		Steps: []Step{
			// Computers enabled for the runner tool group (TodoWrite); none paired.
			StartServer{Proc: "A", Machines: true},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s9", "count "+fakeup.Marker("main"), "runner")},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitGate{Gate: "g9", Timeout: 20 * sec},
			WaitFor{Stream: "chat", Type: "TEXT_MESSAGE_CONTENT", N: 3, Timeout: 10 * sec, SaveOffset: "last"},
			CloseStream{Stream: "chat"},
			OpenSSE{Stream: "resume", Proc: "A", Path: events + "?offset={{last}}"},
			WaitFor{Stream: "resume", Type: "CUSTOM", Name: "replay_end", Timeout: 10 * sec},
			ReleaseGate{Gate: "g9"},
			WaitFor{Stream: "resume", Type: "RUN_FINISHED", Timeout: 20 * sec},
			WaitStreamEnd{Stream: "resume", Timeout: 10 * sec},
			OpenSSE{Stream: "second", Proc: "A", Path: "/v1/chat", Body: inSession(agentChat("run-s9-round", "again "+fakeup.Marker("round"), "runner"))},
			WaitGate{Gate: "g9round", Timeout: 20 * sec},
			WaitFor{Stream: "second", Type: "TEXT_MESSAGE_CONTENT", Timeout: 10 * sec},
			OpenSSE{Stream: "round", Proc: "A", Path: events + "?from=round"},
			WaitFor{Stream: "round", Type: "CUSTOM", Name: "replay_end", Timeout: 10 * sec},
			ReleaseGate{Gate: "g9round"},
			WaitStreamEnd{Stream: "round", Timeout: 20 * sec},
			WaitStreamEnd{Stream: "second", Timeout: 20 * sec},
			OpenSSE{Stream: "after end", Proc: "A", Path: events + "?offset=" + pastEnd},
			WaitStreamEnd{Stream: "after end", Timeout: 10 * sec},
		},
	}
}
