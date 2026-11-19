package chat

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	"github.com/mochyai/mochy/internal/agui"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/host/compat/kit"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

func send(text string) map[string]any {
	return map[string]any{"runId": "run-1", "sessionId": "b1", "messages": []any{userMessage(text)},
		"forwardedProps": map[string]any{"model": "difftest-model", "mode": "chat"}}
}

// Ports TestChatAdmissionErrorsKeepHTTPStatusBeforeRunStarted and
// TestChatAdmissionQueuedReturns (row 6): 503, 409 and the 202 receipt are
// JSON, never an event stream.
func TestChatAdmissionStatusesBeforeStream(t *testing.T) {
	// Ports TestShutdownTimeoutDoesNotCancelRun's last step (s3): a user
	// message sent while the process drains is queued, not admitted as a
	// run, and answered with its pending turn's receipt.
	t.Run("draining queues the message", func(t *testing.T) {
		for name, body := range map[string]map[string]any{
			"send": send("hi"),
			"new conversation": {"runId": "run-1", "messages": []any{userMessage("hi")},
				"forwardedProps": map[string]any{"mode": "chat"}},
		} {
			w := newWorld(t)
			w.draining = true
			key, _ := kit.AdmitKey("run-1") // a valid id
			it, err := inboxdomain.RestoreItem(inboxdomain.ItemSnapshot{ID: "it_1", Owner: owner, Branch: "b1",
				Kind: inboxdomain.Turn, Mode: inboxdomain.NextCall, Content: inboxdomain.Content{Text: "hi"},
				Key: inboxdomain.IdempotencyKey(key), Seq: 7, State: inboxdomain.StatePending})
			if err != nil {
				t.Fatal(err)
			}
			w.items = []inboxdomain.Item{it}
			w.admitOut = runapp.AdmitOutput{Tree: "t1", Branch: "b1", Item: "it_1", Queued: true}
			rec := w.do(http.MethodPost, "/v1/chat", body)
			b := jsonBody(t, rec)
			if rec.Code != http.StatusAccepted || b["threadId"] != "t1" || b["sessionId"] != "b1" || b["id"] != float64(7) ||
				b["submission_id"] != "run-1" || b["status"] != "pending" || b["deliver"] != "next_call" {
				t.Fatalf("%s: %d %v, want the 202 receipt", name, rec.Code, b)
			}
			if len(w.admitted) != 1 || !queueRequested(w.admitted[0]) {
				t.Fatalf("%s: admissions %+v, want one that queues", name, w.admitted)
			}
		}
	})
	t.Run("draining refuses continue", func(t *testing.T) {
		w := newWorld(t)
		w.draining = true
		body := map[string]any{"runId": "run-1", "sessionId": "b1", "continue": true, "messages": []any{}}
		rec := w.do(http.MethodPost, "/v1/chat", body)
		if b := jsonBody(t, rec); rec.Code != http.StatusServiceUnavailable || b["code"] != "SERVICE_UNAVAILABLE" {
			t.Fatalf("%d %v, want 503 SERVICE_UNAVAILABLE", rec.Code, b)
		}
		if len(w.admitted) != 0 {
			t.Fatalf("admitted %v while draining", w.admitted)
		}
	})
	t.Run("key reused", func(t *testing.T) {
		w := newWorld(t)
		w.admitErr = fmt.Errorf("x: %w", rundomain.ErrIdempotencyConflict)
		rec := w.do(http.MethodPost, "/v1/chat", send("hi"))
		if b := jsonBody(t, rec); rec.Code != http.StatusConflict || b["code"] != "RUN_CONFLICT" {
			t.Fatalf("%d %v, want 409 RUN_CONFLICT", rec.Code, b)
		}
	})
	t.Run("queued", func(t *testing.T) {
		w := newWorld(t)
		it, err := inboxdomain.RestoreItem(inboxdomain.ItemSnapshot{ID: "it_q", Owner: owner, Branch: "b1",
			Kind: inboxdomain.Turn, Mode: inboxdomain.Queued, Content: inboxdomain.Content{Text: "hi"},
			Key: "run-1", Seq: 12, State: inboxdomain.StatePending})
		if err != nil {
			t.Fatal(err)
		}
		w.items = []inboxdomain.Item{it}
		w.admitOut = runapp.AdmitOutput{Tree: "t1", Branch: "b1", Item: "it_q", Queued: true}
		rec := w.do(http.MethodPost, "/v1/chat", send("hi"))
		b := jsonBody(t, rec)
		if rec.Code != http.StatusAccepted || b["threadId"] != "t1" || b["sessionId"] != "b1" || b["id"] != float64(12) ||
			b["submission_id"] != "run-1" || b["status"] != "pending" || b["deliver"] != "next_call" {
			t.Fatalf("%d %v, want the 202 receipt", rec.Code, b)
		}
	})
}

// Ports TestChatHandler_NothingToContinueReportsRunError and the other
// refusals that stream: a 200 event stream whose only event is RUN_ERROR.
func TestChatRefusalsStreamOnlyRunError(t *testing.T) {
	cases := []struct {
		err        error
		code, text string
	}{
		{rundomain.ErrSlotBusy, "RUN_ACTIVE", textRunActive},
		{rundomain.ErrNotContinuable, "nothing_to_continue", textNothingToRun},
		{convdomain.ErrTreeNotFound, "invalid_thread", "invalid thread"},
		{convdomain.ErrBranchDeleted, "invalid_session", "invalid session"},
		{rundomain.ErrRunCancelled, "cancelled", "run was cancelled"},
		{errors.New("disk on fire"), "internal_error", "internal error"},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			w := newWorld(t)
			w.admitErr = fmt.Errorf("admit: %w", c.err)
			rec := w.do(http.MethodPost, "/v1/chat", send("hi"))
			evs := events(t, rec)
			if rec.Code != http.StatusOK || len(evs) != 1 || evs[0].m["type"] != "RUN_ERROR" ||
				evs[0].m["code"] != c.code || evs[0].m["message"] != c.text || evs[0].id != -1 {
				t.Fatalf("%d %v, want only RUN_ERROR %s %q", rec.Code, evs, c.code, c.text)
			}
		})
	}
	w := newWorld(t)
	rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "a:b", "messages": []any{userMessage("x")}})
	if evs := events(t, rec); len(evs) != 1 || evs[0].m["code"] != "invalid_session" {
		t.Fatalf("malformed sessionId: %v", evs)
	}
}

func TestChatContentRefusalsAre400(t *testing.T) {
	for _, c := range []struct {
		err  error
		code string
	}{{runapp.ErrUnsupportedContent, kit.CodeUnsupportedPart}} {
		w := newWorld(t)
		w.admitErr = c.err
		rec := w.do(http.MethodPost, "/v1/chat", send(""))
		if b := jsonBody(t, rec); rec.Code != http.StatusBadRequest || b["code"] != c.code {
			t.Fatalf("%v: %d %v, want 400 %s", c.err, rec.Code, b, c.code)
		}
	}
}

// Each body shape reaches its native admission: sessionId sends on that
// branch, threadId on the tree's last active branch, neither starts a
// tree, continue continues; the selection carries preset, model id and the
// thinking level as sent (true is high), which routing maps onto the
// model's ladder; a continue choosing nothing keeps the last
// run's config.
func TestChatDispatch(t *testing.T) {
	w := newWorld(t)
	w.last["t9"] = "b9"
	w.admitErr = rundomain.ErrSlotBusy
	on := true
	props := map[string]any{"model": "difftest-model", "mode": "agent", "thinking": on}
	w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r1", "sessionId": "b1", "messages": []any{userMessage("a")}, "forwardedProps": props})
	w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r2", "threadId": "t9", "messages": []any{userMessage("b")}})
	w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r3", "messages": []any{userMessage("c")}, "forwardedProps": map[string]any{"agent": "p7", "thinking": false}})
	w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r4", "continue": true, "sessionId": "b1"})
	if len(w.admitted) != 4 {
		t.Fatalf("admitted %d, want 4", len(w.admitted))
	}
	s, ok := w.admitted[0].(runapp.SendInput)
	if !ok || s.Branch != "b1" || s.Key != "r1" || s.ClientID != "c1" || s.Message.Content != "a" || s.Agent == nil ||
		s.Agent.Inline == nil || s.Agent.PresetID != "" || s.Agent.Model != "mdl1" || s.Agent.Thinking == nil || *s.Agent.Thinking != kernel.ThinkingHigh {
		t.Fatalf("sessionId send: %#v %+v", w.admitted[0], s.Agent)
	}
	// Nothing chosen is chat, as the old system resolved every request.
	if s, ok := w.admitted[1].(runapp.SendInput); !ok || s.Branch != "b9" || s.Agent == nil || s.Agent.PresetID != "builtin:chat" {
		t.Fatalf("threadId send: %#v", w.admitted[1])
	}
	a, ok := w.admitted[2].(runapp.AdmitRunInput)
	if !ok || a.Target.Kind != rundomain.TargetNewTree || a.Agent.PresetID != "p7" || *a.Agent.Thinking != kernel.ThinkingOff {
		t.Fatalf("new tree: %#v", w.admitted[2])
	}
	if c, ok := w.admitted[3].(runapp.ContinueInput); !ok || c.Branch != "b1" || c.Key != "r4" || c.Agent != nil {
		t.Fatalf("continue: %#v", w.admitted[3])
	}
	// A continue's switchChannel and channel reach the routes, under the
	// admit key, before it is admitted (old channelChoice).
	w.do(http.MethodPost, "/v1/chat", map[string]any{"runId": "r5", "continue": true, "sessionId": "b1",
		"switchChannel": true, "channel": "p2"})
	if !slices.Equal(w.continues, []string{"b1 r4 false ", "b1 r5 true p2"}) || len(w.admitted) != 5 {
		t.Fatalf("continues %v, admitted %d", w.continues, len(w.admitted))
	}
	if rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"threadId": "t-unknown", "messages": []any{userMessage("x")}}); events(t, rec)[0].m["code"] != "invalid_thread" {
		t.Fatalf("unknown thread: %s", rec.Body.String())
	}
}

// A continue on another owner's branch records nothing for the routes and
// reaches no admission: the stream is only RUN_ERROR forbidden, as the old
// prepareRun refused the branch before channelChoice read anything.
func TestChatContinueOnAnotherOwnersBranch(t *testing.T) {
	for _, body := range []map[string]any{
		{"runId": "r1", "continue": true, "sessionId": "b2"},
		{"runId": "r2", "continue": true, "sessionId": "b2", "switchChannel": true, "channel": "p2"},
	} {
		w := newWorld(t)
		w.owners["b2"] = "u2"
		evs := events(t, w.do(http.MethodPost, "/v1/chat", body))
		if len(evs) != 1 || evs[0].m["type"] != "RUN_ERROR" || evs[0].m["code"] != "forbidden" {
			t.Fatalf("%v: %v, want only RUN_ERROR forbidden", body, evs)
		}
		if len(w.continues) != 0 || len(w.admitted) != 0 {
			t.Fatalf("%v: continues %v, admitted %d", body, w.continues, len(w.admitted))
		}
	}
}

// The admitted run streams in the same response: RUN_STARTED with the
// run's metadata, the chunks, the terminal event (row 14: the original
// start time); a user stop ends with RUN_ERROR cancelled (row 21).
func TestChatStreamsAdmittedRun(t *testing.T) {
	w := newWorld(t)
	w.models[0].Key = "difftest-model-key"
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	w.addRun("x1", "b1", "run-1", nil, at)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Cancelled},
		agui.NewTextMessageStart("m"), agui.NewTextMessageContent("m", "hel"))
	w.admitOut = runapp.AdmitOutput{Run: "x1", Exec: "x1", Tree: "t1", Branch: "b1"}
	evs := events(t, w.do(http.MethodPost, "/v1/chat", send("hi")))
	if len(evs) != 5 {
		t.Fatalf("events %v", evs)
	}
	rs := evs[0].m
	// A chat-mode run on a built-in agent names no agent, as the old one.
	want := map[string]any{"type": "RUN_STARTED", "threadId": "t1", "runId": "run-1", "sessionId": "b1",
		"mode": "chat", "model": "difftest-model-key", "startedAt": at.Format(time.RFC3339)}
	for k, v := range want {
		if rs[k] != v {
			t.Errorf("RUN_STARTED %s = %v, want %v", k, rs[k], v)
		}
	}
	for _, k := range []string{"agentId", "agentName"} {
		if _, ok := rs[k]; ok {
			t.Errorf("RUN_STARTED carries %s for a built-in chat run", k)
		}
	}
	if _, ok := rs["resumeOffset"]; ok {
		t.Error("POST stream carries resumeOffset")
	}
	if evs[1].id != 2 || evs[2].id != 3 || evs[3].m["type"] != "TEXT_MESSAGE_END" || evs[3].id != -1 {
		t.Fatalf("chunks %v", evs[1:4])
	}
	if last := evs[4].m; last["type"] != "RUN_ERROR" || last["code"] != "cancelled" {
		t.Fatalf("terminal %v, want RUN_ERROR cancelled", last)
	}
}

// A run admitted for a saved user agent streams its frozen display name in
// RUN_STARTED on both the live POST stream and GET /events resume, falling
// back to Source.ID only for older snapshots recorded before Name existed.
func TestChatStreamsSavedAgentName(t *testing.T) {
	w := newWorld(t)
	w.models[0].Key = "difftest-model-key"
	at := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
	w.addConfigRun("x1", "b1", "run-1", agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefUser, ID: "agent_rev", Version: 2},
		Name:   "Code Reviewer",
		Model:  "mdl1",
		Mode:   agentdomain.ModeAgent,
	}, nil, at)
	w.stream("x1", execdomain.Outcome{Status: execdomain.Completed}, agui.NewTextMessageStart("m"), agui.NewTextMessageContent("m", "ok"))
	w.admitOut = runapp.AdmitOutput{Run: "x1", Exec: "x1", Tree: "t1", Branch: "b1"}

	postEvs := events(t, w.do(http.MethodPost, "/v1/chat", map[string]any{
		"runId": "run-1", "sessionId": "b1", "messages": []any{userMessage("hi")},
		"forwardedProps": map[string]any{"agent": "agent_rev"},
	}))
	rs := postEvs[0].m
	if rs["agentId"] != "agent_rev" || rs["agentName"] != "Code Reviewer" || rs["mode"] != "agent" {
		t.Fatalf("POST RUN_STARTED = %v", rs)
	}

	resumed := events(t, w.do(http.MethodGet, "/v1/sessions/b1/events", nil))[0].m
	if resumed["agentId"] != "agent_rev" || resumed["agentName"] != "Code Reviewer" {
		t.Fatalf("resumed RUN_STARTED = %v", resumed)
	}

	w.addConfigRun("x2", "b2", "run-2", agentdomain.RunConfig{
		Source: agentdomain.PresetRef{Kind: agentdomain.RefUser, ID: "agent_legacy", Version: 1},
		Model:  "mdl1",
		Mode:   agentdomain.ModeAgent,
	}, nil, at)
	w.stream("x2", execdomain.Outcome{Status: execdomain.Completed}, agui.NewTextMessageStart("m"))
	legacy := events(t, w.do(http.MethodGet, "/v1/sessions/b2/events", nil))[0].m
	if legacy["agentId"] != "agent_legacy" || legacy["agentName"] != "agent_legacy" {
		t.Fatalf("legacy RUN_STARTED = %v", legacy)
	}
}

// queueRequested reports whether an admission asked to queue its message.
func queueRequested(in any) bool {
	switch in := in.(type) {
	case runapp.SendInput:
		return in.Queue
	case runapp.AdmitRunInput:
		return in.Queue
	}
	return false
}
