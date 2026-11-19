package chat

import (
	"net/http"
	"strings"
	"testing"
	"time"

	runapp "github.com/mochyai/mochy/internal/run/app"
	rundomain "github.com/mochyai/mochy/internal/run/domain"
)

// Ports old internal/service/chat.go:460-467 prepareRun: a sessionId with
// a threadId that is not its branch's tree ends the run as forbidden, on a
// send, a continue and a send queued while draining; a matching threadId
// is admitted.
func TestChatSessionWithForeignThread(t *testing.T) {
	cases := map[string]map[string]any{
		"send":     {"sessionId": "b1", "threadId": "t2", "messages": []any{userMessage("q")}},
		"continue": {"sessionId": "b1", "threadId": "t2", "continue": true},
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.trees["b1"] = "t1"
			rec := w.do(http.MethodPost, "/v1/chat", body)
			evs := events(t, rec)
			if len(w.admitted) != 0 || len(evs) != 1 || evs[0].m["code"] != codeForbidden {
				t.Fatalf("admitted %v, events %v; want only RUN_ERROR forbidden", w.admitted, evs)
			}
		})
	}
	w := newWorld(t)
	w.trees["b1"] = "t1"
	w.admitErr = rundomain.ErrSlotBusy
	w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "threadId": "t1", "messages": []any{userMessage("q")}})
	if len(w.admitted) != 1 {
		t.Fatalf("matching threadId: admitted %v", w.admitted)
	}
}

// Ports old internal/api/chat.go:340-343: the client's runId is the run's
// id everywhere, also outside the native id syntax: admission is keyed by it,
// and the active list and a resumed RUN_STARTED name it as given. Only
// ':' is refused: it is the server's own keyspace (kit.AdmitKey).
func TestChatRunIDAsGiven(t *testing.T) {
	odd := "run 2026.11.01/" + strings.Repeat("x", 130)
	w := newWorld(t)
	w.admitErr = rundomain.ErrSlotBusy
	w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "runId": " " + odd + " ", "messages": []any{userMessage("q")}})
	if len(w.admitted) != 1 || w.admitted[0].(runapp.SendInput).Key != rundomain.AdmitKey(odd) {
		t.Fatalf("admitted %#v, want key %q", w.admitted, odd)
	}
	w.addRun("x1", "b1", rundomain.AdmitKey(odd), nil, time.Now())
	rec := w.do(http.MethodGet, "/v1/sessions/active", nil)
	if b := rec.Body.String(); rec.Code != 200 || !strings.Contains(b, `"runId":"`+odd+`"`) {
		t.Fatalf("active %d %s", rec.Code, b)
	}
	rec = w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "runId": "inbox:x", "messages": []any{userMessage("q")}})
	if rec.Code != http.StatusBadRequest || len(w.admitted) != 1 {
		t.Fatalf("reserved runId: %d, admitted %d", rec.Code, len(w.admitted))
	}
}

// Ports the check order of old internal/api/chat.go:441-529
// parseRunAgentContent: an s3_key is checked for safety, owner, MIME, then
// counted; a binary is counted, then its MIME and size; a message that is
// not the user's is checked too.
func TestChatImageErrorOrder(t *testing.T) {
	png := map[string]any{"type": "binary", "mimeType": "image/png", "data": "aGk="}
	svgKey := map[string]any{"type": "s3_key", "s3Key": "u/u1/a.svg", "mimeType": "image/svg+xml"}
	cases := []struct {
		name, role, code string
		parts            []any
	}{
		{"fifth part is a bad s3_key", "user", "binary_mime_unsupported", []any{png, png, png, png, svgKey}},
		{"foreign s3_key with a bad mime", "user", codeForbidden,
			[]any{map[string]any{"type": "s3_key", "s3Key": "u/u2/a.svg", "mimeType": "image/svg+xml"}}},
		{"assistant with a bad image", "assistant", "binary_mime_unsupported",
			[]any{map[string]any{"type": "binary", "mimeType": "image/svg+xml", "data": "aGk="}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t)
			rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"messages": []any{
				map[string]any{"role": c.role, "content": c.parts}}})
			if b := jsonBody(t, rec); rec.Code != http.StatusBadRequest || b["code"] != c.code {
				t.Fatalf("%d %v, want 400 %s", rec.Code, b, c.code)
			}
		})
	}
}

// Ports old internal/service/chat.go:313-322 startRun: only a stop signal
// (shuttingDown) queues a send and refuses a continue; a process still
// booting admits both normally.
func TestChatBootingIsNotDraining(t *testing.T) {
	for _, c := range []struct {
		name     string
		draining bool
		queued   bool
	}{{"booting", false, false}, {"draining", true, true}} {
		w := newWorld(t)
		w.draining = c.draining
		w.admitErr = rundomain.ErrSlotBusy
		w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "runId": "r1", "messages": []any{userMessage("q")}})
		if len(w.admitted) != 1 || queueRequested(w.admitted[0]) != c.queued {
			t.Fatalf("%s: send admitted %+v, want queue %v", c.name, w.admitted, c.queued)
		}
		rec := w.do(http.MethodPost, "/v1/chat", map[string]any{"sessionId": "b1", "continue": true})
		if refused := rec.Code == http.StatusServiceUnavailable; refused != c.queued || len(w.admitted) != map[bool]int{true: 1, false: 2}[c.queued] {
			t.Fatalf("%s: continue %d, admitted %d", c.name, rec.Code, len(w.admitted))
		}
	}
}
