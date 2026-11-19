package scenario

import (
	"net/http"

	"github.com/mochyai/difftest/fakeup"
)

// PlainSend is S4: a new conversation, a reply in three chunks after a
// reasoning prefix, then the active-run list once it ended.
func PlainSend() Scenario {
	return Scenario{
		Name:   "s4-plain-send",
		Assets: []string{"code:chat#3", "code:chat#15", "code:chat#20", "code:chat#21", "memory-1#8", "memory-2#5"},
		Upstream: map[string][]fakeup.Reply{
			"main": {{Text: "hello world", Reasoning: "thinking first", Chunks: 3}},
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s4", "hi "+fakeup.Marker("main"))},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			get("active after", "A", "/v1/sessions/active"),
		},
	}
}

// Stop is S5: a run stopped by session after its second text chunk, a
// second stop of the ended run, and a run stopped by its runId while its
// first model chunk is still held.
func Stop() Scenario {
	return Scenario{
		Name: "s5-stop",
		Assets: []string{"code:chat#51", "commits-3#29", "commits-1#47",
			"03-business-tests-chat row 21", "03-business-tests-chat row 28"},
		Upstream: map[string][]fakeup.Reply{
			"main": {{Text: "one two three four", Chunks: 4, Gate: "g5", GateAt: 2}},
			"held": {{Text: "never sent", Gate: "g5held"}},
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s5", "go "+fakeup.Marker("main"))},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitFor{Stream: "chat", Type: "TEXT_MESSAGE_CONTENT", N: 2, Timeout: 20 * sec},
			WaitGate{Gate: "g5", Timeout: 10 * sec},
			HTTP{Name: "cancel", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/cancel"},
			ReleaseGate{Gate: "g5"},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			HTTP{Name: "cancel again", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{session}}/cancel"},
			OpenSSE{Stream: "held", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s5-held", "wait "+fakeup.Marker("held"))},
			// The gate, not RUN_STARTED, orders the stop: the model call is
			// open and its first chunk not sent.
			WaitGate{Gate: "g5held", Timeout: 20 * sec},
			HTTP{Name: "cancel by run", Proc: "A", Method: http.MethodPost, Path: "/v1/runs/run-s5-held/cancel"},
			ReleaseGate{Gate: "g5held"},
			WaitStreamEnd{Stream: "held", Timeout: 30 * sec},
		},
	}
}

// Continue is S6: a reply cut by the length limit ends output_incomplete;
// continue calls the model on the history without a new user message and
// without the partial text; a second continue has nothing to continue.
func Continue() Scenario {
	return Scenario{
		Name: "s6-continue",
		Assets: []string{"docs-3#2", "docs-3#8", "memory-1#1", "code:chat#8",
			"03-business-tests-chat row 32", "03-business-tests-chat row 33", "03-business-tests-chat row 34", "03-business-tests-chat row 61"},
		Upstream: map[string][]fakeup.Reply{
			"main": append([]fakeup.Reply{{Text: "partial", FinishReason: "length"}, text("continued answer")}, spare(2)...),
		},
		Steps: []Step{
			StartServer{Proc: "A"},
			OpenSSE{Stream: "chat", Proc: "A", Path: "/v1/chat", Body: plainChat("run-s6", "long "+fakeup.Marker("main"))},
			WaitFor{Stream: "chat", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"session": "sessionId"}},
			WaitStreamEnd{Stream: "chat", Timeout: 30 * sec},
			OpenSSE{Stream: "continue", Proc: "A", Path: "/v1/chat", Body: continueChat("run-s6-continue")},
			WaitStreamEnd{Stream: "continue", Timeout: 30 * sec},
			WaitUpstream{Lane: "main", N: 2, Timeout: 5 * sec},
			OpenSSE{Stream: "again", Proc: "A", Path: "/v1/chat", Body: continueChat("run-s6-again")},
			WaitStreamEnd{Stream: "again", Timeout: 30 * sec},
		},
	}
}
