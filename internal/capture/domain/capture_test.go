package domain

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseRetention(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 30 * 24 * time.Hour, "1": 24 * time.Hour, "90": 90 * 24 * time.Hour} {
		if got, err := ParseRetention(raw); err != nil || got != want {
			t.Errorf("%q: %v, %v; want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"0", "-3", "1.5", "30d", " 30", "abc"} {
		if _, err := ParseRetention(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestSummarize(t *testing.T) {
	t0 := time.Date(2026, 10, 7, 10, 0, 0, 0, time.UTC)
	event := func(kind string, at time.Duration, meta string) Event {
		e := Event{Identity: Identity{UserID: "alice"}, Kind: kind, At: t0.Add(at)}
		if meta != "" {
			e.Meta = json.RawMessage(meta)
		}
		return e
	}
	run := event("stream_open", time.Second, "")
	run.ThreadID, run.RunID = "tree", "run"
	c := Summarize("id", "client", []Event{
		event("ui_action", 3*time.Second, ""), run, event("ui_action", -time.Second, ""),
	})
	if c.ID != "id" || c.Source != "client" || c.UserID != "alice" || c.ThreadID != "tree" || c.RunID != "run" ||
		!c.StartedAt.Equal(t0.Add(-time.Second)) || c.DurationMS != 4000 || c.EventCount != 3 || c.HasError || len(c.Incomplete) != 0 || c.Incomplete == nil {
		t.Fatalf("summary %+v", c)
	}
	for name, tc := range map[string]struct {
		events            []Event
		hasError          bool
		incomplete, model string
	}{
		"llm error":          {[]Event{event("llm_error", 0, `{"error":"502"}`)}, true, "[]", ""},
		"llm deadline":       {[]Event{event("llm_error", 0, `{"error":"context deadline exceeded","canceled":false}`)}, true, "[]", ""},
		"llm canceled":       {[]Event{event("llm_error", 0, `{"error":"context canceled","canceled":true}`)}, false, "[]", ""},
		"run error":          {[]Event{event("stream_end", 0, `{"run_error":{"code":"x"}}`)}, true, "[]", ""},
		"plain end":          {[]Event{event("stream_end", 0, `{"run_error":null}`)}, false, "[]", ""},
		"other loss notice":  {[]Event{event("recording_error", 0, `{"recording_error":"metadata snapshot failed"}`)}, false, "[]", ""},
		"truncated, paused":  {[]Event{event("recording_error", 0, `{"recording_error":"truncated"}`), event("recording_paused", 0, "")}, false, "[truncated paused]", ""},
		"server model":       {[]Event{event("provider_config", 0, `{"model":"glm"}`), event("provider_config", 0, `{"model":"later"}`)}, false, "[]", "glm"},
		"api response 500":   {[]Event{event("api_response", 0, `{"status":500}`)}, false, "[]", ""},
		"meta not an object": {[]Event{event("stream_end", 0, `[1]`), event("llm_error", 0, `"x"`)}, true, "[]", ""},
	} {
		c := Summarize("id", "server", tc.events)
		if c.HasError != tc.hasError || fmt.Sprint(c.Incomplete) != tc.incomplete || c.Model != tc.model {
			t.Errorf("%s: has_error=%v incomplete=%v model=%q", name, c.HasError, c.Incomplete, c.Model)
		}
	}
}

func TestPageSize(t *testing.T) {
	for limit, want := range map[int]int{-1: 100, 0: 100, 7: 7, 500: 500, 501: 500} {
		if got := (CaptureQuery{Limit: limit}).PageSize(); got != want {
			t.Errorf("Limit %d: %d, want %d", limit, got, want)
		}
	}
}

func TestParseTurnID(t *testing.T) {
	const id = "6f1c2a52-3b5e-4c55-9f61-6f1f3a1d2e7b"
	for _, raw := range []string{id, strings.ToUpper(id), "urn:uuid:" + id, "{" + id + "}", strings.ReplaceAll(id, "-", "")} {
		if got, err := ParseTurnID(raw); err != nil || got != id {
			t.Errorf("%q: %q, %v", raw, got, err)
		}
	}
	for _, raw := range []string{"", "not-a-uuid", id[:35], id + "0", strings.Replace(id, "6", "g", 1), strings.Replace(id, "-", "_", 1)} {
		if _, err := ParseTurnID(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestSessionHistoryRead(t *testing.T) {
	for _, c := range []struct {
		method, url, want string
		ok                bool
	}{
		// Legacy history reads.
		{"GET", "/api/v1/sessions/s1", "s1", true},
		{"GET", "/api/v1/sessions/s1?view=full", "s1", true},
		{"GET", "/api/v1/sessions/s1/inbox", "", false},
		{"POST", "/api/v1/sessions/s1", "", false},
		{"GET", "/api/v1/models", "", false},
		// Native history/messages reads.
		{"GET", "/api/branches/b1/messages", "b1", true},
		{"GET", "/api/branches/b1/messages?limit=50", "b1", true},
		{"GET", "/api/branches/b1/history", "b1", true},
		{"GET", "/api/branches/b1/history?view=full", "b1", true},
		{"POST", "/api/branches/b1/history", "", false},
		{"GET", "/api/branches/b1/inbox", "", false},
		{"GET", "/api/branches/b1/events", "", false},
		{"GET", "/api/branches/b1", "", false},
		{"GET", "/api/branches//messages", "", false},
		// Native run admission POSTs.
		{"POST", "/api/trees", "", true},
		{"POST", "/api/trees?source=web", "", true},
		{"GET", "/api/trees", "", false},
		{"POST", "/api/trees/", "", false},
		{"POST", "/api/trees/t1", "", false},
		{"POST", "/api/trees/t1/fork", "t1", true},
		{"POST", "/api/trees/t1/fork?from=1", "t1", true},
		{"GET", "/api/trees/t1/fork", "", false},
		{"POST", "/api/trees/t1/fork/extra", "", false},
		{"POST", "/api/branches/b1/messages", "b1", true},
		{"POST", "/api/branches/b1/send-now", "b1", true},
		{"POST", "/api/branches/b1/continue", "b1", true},
		{"POST", "/api/branches/b1/regenerate", "b1", true},
		{"GET", "/api/branches/b1/send-now", "", false},
		{"GET", "/api/branches/b1/continue", "", false},
		{"GET", "/api/branches/b1/regenerate", "", false},
		{"DELETE", "/api/branches/b1", "", false},
		{"PATCH", "/api/branches/b1", "", false},
		{"PUT", "/api/branches/b1/messages", "", false},
		{"POST", "/api/branches/b1/cancel", "", false},
		{"POST", "/api/models", "", false},
	} {
		if got, ok := SessionHistoryRead(c.method, c.url); got != c.want || ok != c.ok {
			t.Errorf("%s %s: %q %v, want %q %v", c.method, c.url, got, ok, c.want, c.ok)
		}
	}
}

// Only allowlisted response headers are recorded.
func TestSafeHeaders(t *testing.T) {
	h := SafeHeaders(http.Header{"Content-Type": {"text/event-stream"}, "Set-Cookie": {"secret"}, "X-Request-Id": {"r1"}})
	if len(h) != 2 || h.Get("Content-Type") != "text/event-stream" || h.Get("X-Request-Id") != "r1" {
		t.Fatalf("headers %v", h)
	}
}
