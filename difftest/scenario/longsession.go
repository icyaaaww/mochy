package scenario

import (
	"fmt"
	"net/http"
	"time"

	"github.com/mochyai/difftest/fakeup"
)

// longRounds is how many rounds with tool calls each branch of
// LongSession runs before its closing answer.
const longRounds = 15

// longBranch is an agent-mode body that continues the tree saved as
// {{thread}} after the message saved as parent.
func longBranch(run, text, parent string) map[string]any {
	body := agentChat(run, text)
	body["threadId"] = "{{thread}}"
	body["branchParentMessageId"] = JSON(parent)
	return body
}

// longGate names the gate that holds round n of a branch.
func longGate(branch string, n int) string { return fmt.Sprintf("l19%s%02d", branch, n) }

// longReplies are a branch's scripted rounds: one tool call each, on ids
// only this branch uses (token-NN), TaskStop and write_stdin in turn, then
// the closing text. Each reply waits at its own gate. Two calls in one
// reply are left out: the old system answers them in the order its
// goroutines finish, which differs from run to run.
func longReplies(branch, token string) []fakeup.Reply {
	var out []fakeup.Reply
	for n := 1; n <= longRounds; n++ {
		id := fmt.Sprintf("%s-%02d", token, n)
		c := call("TaskStop", map[string]any{"task_id": id})
		if n%2 == 0 {
			c = call("write_stdin", map[string]any{"session_id": id})
		}
		out = append(out, fakeup.Reply{Calls: []fakeup.Call{c}, Gate: longGate(branch, n)})
	}
	return append(out, fakeup.Reply{Text: "closing answer of branch " + branch, Gate: longGate(branch, longRounds+1)})
}

// LongSession is S19 (HARN-C2-1): one conversation, two branches grown from
// the same reply, each running 15 rounds with tool calls and a closing
// answer, 33 model calls in all. The branches advance one request at a
// time, alternately, through gates, so both runs are open all along and
// every request of one is made while the other is held mid-round. After
// them the same process carries a dropped-and-resumed stream, an image
// message, an answered question, and a SIGTERM drain with a second server
// on the same database.
// The record is compared frame by frame with the old system's; the
// invariants of Plan are checked on it besides: the model calls are the
// planned ones, no token of one branch is in anything of the other, and
// every tool call has one result.
func LongSession() Scenario {
	history := func(branch string) string { return "history " + branch }
	steps := []Step{
		StartServer{Proc: "A", Blob: true, AskTimeout: 600 * sec, ShutdownBudget: 20 * sec},
		OpenSSE{Stream: "root", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s19-root", "Open the long session "+fakeup.Marker("root"))},
		WaitFor{Stream: "root", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"thread": "threadId", "rootSession": "sessionId"}},
		WaitStreamEnd{Stream: "root", Timeout: 30 * sec},
		HTTP{Name: "root history", Proc: "A", Method: http.MethodGet, Path: "/v1/sessions/{{rootSession}}",
			Save: map[string]string{"reply": "messages.1.id"}},
		OpenSSE{Stream: "a", Proc: "A", Path: "/v1/chat", Body: longBranch("run-s19-a", "Branch A "+fakeup.Marker("ba"), "reply")},
		WaitFor{Stream: "a", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"sa": "sessionId"}},
		OpenSSE{Stream: "b", Proc: "A", Path: "/v1/chat", Body: longBranch("run-s19-b", "Branch B "+fakeup.Marker("bb"), "reply")},
		WaitFor{Stream: "b", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"sb": "sessionId"}},
		WaitGate{Gate: longGate("a", 1), Timeout: 20 * sec},
		WaitGate{Gate: longGate("b", 1), Timeout: 20 * sec},
	}
	// Round n of a branch is released, and its next request waited for
	// before the other branch moves: the tool result of round n is in that
	// next request.
	for n := 1; n <= longRounds; n++ {
		for _, b := range []string{"a", "b"} {
			steps = append(steps,
				ReleaseGate{Gate: longGate(b, n)},
				WaitGate{Gate: longGate(b, n+1), Timeout: 20 * sec})
		}
	}
	// The branches end one after the other, so the list read after the first
	// finds the second held at its closing answer, running.
	done := func(branch, session string) []Step {
		return []Step{
			ReleaseGate{Gate: longGate(branch, longRounds+1)},
			WaitStreamEnd{Stream: branch, Timeout: 30 * sec},
			Poll{Name: "branch " + branch + " done", Proc: "A", Path: "/v1/sessions/activity",
				Field: activityOf(session, "latest_run.status"), Want: "succeeded", Timeout: 30 * sec},
			HTTP{Name: history(branch), Proc: "A", Method: http.MethodGet, Path: "/v1/sessions/{{" + session + "}}"},
		}
	}
	steps = append(steps, done("a", "sa")...)
	steps = append(steps, done("b", "sb")...)

	// Resume: a third conversation drops the stream after three of five
	// chunks and reads on from the last SSE id it saw.
	events := "/v1/sessions/{{rsession}}/events"
	steps = append(steps,
		OpenSSE{Stream: "resume", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s19-resume", "resume "+fakeup.Marker("resume"))},
		WaitFor{Stream: "resume", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"rsession": "sessionId"}},
		WaitGate{Gate: "g19r", Timeout: 20 * sec},
		WaitFor{Stream: "resume", Type: "TEXT_MESSAGE_CONTENT", N: 3, Timeout: 10 * sec, SaveOffset: "rlast"},
		CloseStream{Stream: "resume"},
		OpenSSE{Stream: "resume tail", Proc: "A", Path: events + "?offset={{rlast}}"},
		WaitFor{Stream: "resume tail", Type: "CUSTOM", Name: "replay_end", Timeout: 10 * sec},
		ReleaseGate{Gate: "g19r"},
		WaitFor{Stream: "resume tail", Type: "RUN_FINISHED", Timeout: 20 * sec},
		WaitStreamEnd{Stream: "resume tail", Timeout: 10 * sec},
	)

	// Image: a fourth conversation sends an inline image and reads the
	// conversation back with it in the history.
	inline := map[string]any{"type": "binary", "mimeType": "image/png", "data": pngBase64}
	steps = append(steps,
		OpenSSE{Stream: "image", Proc: "A", Path: "/v1/chat",
			Body: imageChat("run-s19-image", "image "+fakeup.Marker("image"), inline)},
		WaitFor{Stream: "image", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"isession": "sessionId"}},
		WaitStreamEnd{Stream: "image", Timeout: 30 * sec},
		get("image history", "A", "/v1/sessions/{{isession}}"),
	)

	// Ask: a fifth conversation parks on a question, which is answered in
	// the pending list, and the answer reaches the next model call.
	questions := "/v1/sessions/{{asession}}/questions"
	ask, answers := askCall(), askAnswers()
	steps = append(steps,
		OpenSSE{Stream: "ask", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s19-ask", "ask "+fakeup.Marker("ask"))},
		WaitFor{Stream: "ask", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"asession": "sessionId"}},
		WaitFor{Stream: "ask", Type: "CUSTOM", Name: "ask_user_question", Timeout: 20 * sec,
			Save: map[string]string{"acall": "value.tool_call_id"}},
		get("ask pending", "A", questions),
		Sleep{For: 500 * time.Millisecond},
		HTTP{Name: "ask presence", Proc: "A", Method: http.MethodPost, Path: questions + "/{{acall}}/presence",
			Body: map[string]any{"client": "difftest-tab", "watching": true, "seq": 1}},
		HTTP{Name: "ask answer", Proc: "A", Method: http.MethodPost, Path: questions + "/{{acall}}/answer", Body: answers},
		HTTP{Name: "ask answer again", Proc: "A", Method: http.MethodPost, Path: questions + "/{{acall}}/answer", Body: answers},
		WaitUpstream{Lane: "ask", N: 2, Timeout: 20 * sec},
		WaitStreamEnd{Stream: "ask", Timeout: 30 * sec},
	)

	// Drain: a sixth conversation is held mid-round, the server gets
	// SIGTERM, a chat and a queued message arrive during the drain, and a
	// second server on the same database answers both exactly once.
	steps = append(steps,
		OpenSSE{Stream: "drain first", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s19-drain", "first "+fakeup.Marker("drainfirst"))},
		WaitFor{Stream: "drain first", Type: "RUN_STARTED", Timeout: 20 * sec, Save: map[string]string{"dsession": "sessionId"}},
		WaitGate{Gate: "g19d", Timeout: 20 * sec},
		Signal{Proc: "A"},
		Sleep{For: 500 * time.Millisecond},
		OpenSSE{Stream: "drain second", Proc: "A", Path: "/v1/chat", Body: agentChat("run-s19-second", "second "+fakeup.Marker("drainsecond"))},
		WaitStreamEnd{Stream: "drain second", Timeout: 5 * sec},
		HTTP{Name: "queue during drain", Proc: "A", Method: http.MethodPost, Path: "/v1/sessions/{{dsession}}/inbox",
			Body: userMessage("queued " + fakeup.Marker("drainqueued"))},
		ReleaseGate{Gate: "g19d"},
		WaitFor{Stream: "drain first", Type: "TEXT_MESSAGE_END", Timeout: 30 * sec},
		CloseStream{Stream: "drain first", Through: "TEXT_MESSAGE_END"},
		WaitExit{Proc: "A", Timeout: 30 * sec},
		StartServer{Proc: "B", Blob: true, AskTimeout: 600 * sec, ShutdownBudget: 20 * sec},
		WaitUpstream{Lane: "drainqueued", N: 1, Timeout: 20 * sec},
		Sleep{For: 3 * time.Second},
		get("drain session on B", "B", "/v1/sessions/{{dsession}}"),
		get("drain inbox on B", "B", "/v1/sessions/{{dsession}}/inbox"),
	)

	return Scenario{
		Name:   "s19-long-session",
		Assets: []string{"HARN-C2-1", "code:chat#3", "code:conversation#63", "code:execution#81"},
		Upstream: map[string][]fakeup.Reply{
			"root":        {text("the long session is open")},
			"ba":          longReplies("a", "alpha"),
			"bb":          longReplies("b", "beta"),
			"resume":      {{Text: "one two three four five", Chunks: 5, Gate: "g19r", GateAt: 3}},
			"image":       {text("the long image was seen")},
			"ask":         {{Calls: []fakeup.Call{ask}}, text("ready to start")},
			"drainfirst":  {{Text: "the drained round", Gate: "g19d"}},
			"drainqueued": {text("the queued message answered")},
			"drainsecond": {text("the second message answered")},
		},
		Steps: steps,
		Plan: &Plan{Branches: []Branch{
			{Token: "alpha", Lane: "ba", Stream: "a", History: history("a")},
			{Token: "beta", Lane: "bb", Stream: "b", History: history("b")},
		}},
	}
}
