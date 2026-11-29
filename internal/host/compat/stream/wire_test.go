package stream

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// RUN_STARTED names the agent only as the old one did: a saved agent in
// agent mode. A mode-only request runs a built-in agent, and a chat-mode
// run never names one (old resolveRunConfig, s4/s8 goldens).
func TestRunStartedFields(t *testing.T) {
	cases := []struct {
		name, agent, agentName, mode string
		named                        bool
	}{
		{"chat mode only", "builtin:chat", "Chat", "chat", false},
		{"agent mode only", "builtin:agent", "Agent", "agent", false},
		{"saved agent", "a-1", "Writer", "agent", true},
		{"saved agent in chat mode", "a-1", "Writer", "chat", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := started
			s.Agent, s.AgentName, s.Mode = c.agent, c.agentName, c.mode
			rec := httptest.NewRecorder()
			Serve(rec, httptest.NewRequest(http.MethodGet, "/x", nil), s, Fresh(),
				(&follower{l: newLog(t).genStart(1, 0).seal(completed)}).follow)
			ev := parse(t, rec.Body.String())[0].ev
			for k, v := range map[string]string{"threadId": "t1", "runId": "run-1", "sessionId": "b1",
				"mode": c.mode, "model": "M", "protocolVersion": "1.0"} {
				if ev[k] != v {
					t.Errorf("%s = %v, want %q", k, ev[k], v)
				}
			}
			_, hasID := ev["agentId"]
			_, hasName := ev["agentName"]
			if c.named && (ev["agentId"] != c.agent || ev["agentName"] != c.agentName) {
				t.Fatalf("agentId %v agentName %v, want %q %q", ev["agentId"], ev["agentName"], c.agent, c.agentName)
			}
			if !c.named && (hasID || hasName) {
				t.Fatalf("RUN_STARTED names agent %v/%v, want neither", ev["agentId"], ev["agentName"])
			}
		})
	}
}

// Every event carries the old timestamp, unix ms of its write: lifecycle,
// data, CUSTOM, the closes before the terminal event and the terminal one.
func TestEveryEventHasTimestamp(t *testing.T) {
	l := newLog(t).genStart(1, 0).openRound(1, "n0").
		ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "x")).
		custom(runevent.MessageUsageName, map[string]string{"message_id": "m"}).
		seal(completed)
	before := time.Now().UnixMilli()
	fs, _ := serve(t, Fresh(), &follower{l: l})
	after := time.Now().UnixMilli()
	if len(fs) < 5 {
		t.Fatalf("frames %s", types(fs))
	}
	for _, f := range fs {
		ts, ok := f.ev["timestamp"].(float64)
		if !ok || int64(ts) < before || int64(ts) > after {
			t.Fatalf("%s timestamp %v, want unix ms in [%d, %d]", types([]frame{f}), f.ev["timestamp"], before, after)
		}
	}
}

// The close of a round that ended the run incomplete carries no id, as the
// old terminal closes did (s5 stop, s6 length cut); a completed run's, and
// one the stream goes on after, keep theirs; a round with calls never
// holds its close.
func TestIncompleteRoundCloseHasNoID(t *testing.T) {
	text := func() *log {
		return newLog(t).genStart(1, 0).openRound(1, "n0").
			ev(runevent.NewTextMessageStart("m"), runevent.NewTextMessageContent("m", "x"), runevent.NewTextMessageEnd("m"))
	}
	cases := []struct {
		name string
		l    *log
		want string
	}{
		{"stopped", text().seal(domain.Outcome{Status: domain.Cancelled}),
			"RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 TEXT_MESSAGE_END RUN_ERROR"},
		{"length cut", text().seal(domain.Outcome{Status: domain.Failed, FailureKind: runevent.FailureOutputTruncated}),
			"RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 TEXT_MESSAGE_END RUN_ERROR"},
		{"completed", text().seal(completed),
			"RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 TEXT_MESSAGE_END#4 RUN_FINISHED"},
		{"goes on", text().custom(runevent.MessageUsageName, map[string]string{"message_id": "m"}).seal(domain.Outcome{Status: domain.Cancelled}),
			"RUN_STARTED TEXT_MESSAGE_START#2 TEXT_MESSAGE_CONTENT#3 TEXT_MESSAGE_END#4 message_usage#5 RUN_ERROR"},
		{"round with calls", newLog(t).genStart(1, 0).openRound(1, "n0").
			ev(runevent.NewTextMessageStart("m"), runevent.NewToolCallStart("c", "f", "m"), runevent.NewToolCallEnd("c"),
				runevent.NewTextMessageEnd("m")).seal(domain.Outcome{Status: domain.Cancelled}),
			"RUN_STARTED TEXT_MESSAGE_START#2 TOOL_CALL_START#3 TOOL_CALL_END#4 TEXT_MESSAGE_END#5 RUN_ERROR"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fs, _ := serve(t, Fresh(), &follower{l: c.l})
			if got := types(fs); got != c.want {
				t.Fatalf("frames\n %s\nwant\n %s", got, c.want)
			}
		})
	}
}
