package fakeup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func post(t *testing.T, s *Server, stream bool, msgs ...map[string]any) (int, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"model": "m", "stream": stream, "messages": msgs})
	resp, err := http.Post(s.URL()+"/chat/completions", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func user(text string) map[string]any { return map[string]any{"role": "user", "content": text} }

func TestLanesConsumeTheirOwnQueue(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("a", Reply{Text: "a1"}, Reply{Text: "a2"})
	s.Push("b", Reply{Text: "b1"})
	tests := []struct {
		name, msg, want string
		status          int
	}{
		{"lane a first", "hi " + Marker("a"), "a1", 200},
		{"lane b", "kid " + Marker("b"), "b1", 200},
		{"lane a second", "again " + Marker("a"), "a2", 200},
		{"side call", "no marker", DefaultText, 200},
		{"lane a exhausted", Marker("a"), "has no reply 2", 500},
	}
	for _, tt := range tests {
		status, body := post(t, s, false, user(tt.msg))
		if status != tt.status || !strings.Contains(body, tt.want) {
			t.Errorf("%s: %d %s, want %d containing %q", tt.name, status, body, tt.status, tt.want)
		}
	}
	reqs := s.Requests()
	if len(reqs) != 5 || reqs[3].Lane != "" || reqs[4].Status != 500 || s.Calls("a") != 3 {
		t.Fatalf("recorded %+v", reqs)
	}
}

func TestNewestMarkedMessageWins(t *testing.T) {
	msgs := []Message{{Role: "user", Text: Marker("a")}, {Role: "assistant", Text: Marker("x")},
		{Role: "tool", Text: "no marker"}, {Role: "user", Text: "now " + Marker("b")}, {Role: "tool", Text: "plain"}}
	if got := laneOf(msgs); got != "b" {
		t.Fatalf("lane %q, want b", got)
	}
	if got := laneOf(msgs[:3]); got != "a" {
		t.Fatalf("lane %q, want a (assistant text is ignored)", got)
	}
}

func TestGateHoldsTheStreamUntilRelease(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("g", Reply{Text: "held text", Chunks: 2, Gate: "g1", GateAt: 1})
	reached, err := s.Reached("g1")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() { _, body := post(t, s, true, user(Marker("g"))); done <- body }()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("gate not reached")
	}
	select {
	case body := <-done:
		t.Fatalf("stream ended before release: %s", body)
	case <-time.After(100 * time.Millisecond):
	}
	if err := s.Release("g1"); err != nil {
		t.Fatal(err)
	}
	body := <-done
	if !strings.Contains(body, `"content":"held "`) || !strings.Contains(body, `"content":"text"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatalf("stream %s", body)
	}
	if err := s.Release("nope"); err != ErrUnknownGate {
		t.Fatalf("unknown gate: %v", err)
	}
}

func TestToolCallsStreamWithStableIDs(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("t", Reply{Calls: []Call{{Name: "exec_command", Args: `{"cmd":"true"}`}}})
	_, body := post(t, s, true, user(Marker("t")))
	if !strings.Contains(body, `"id":"call_t_0_0"`) || !strings.Contains(body, `"finish_reason":"tool_calls"`) {
		t.Fatalf("stream %s", body)
	}
	resp, err := http.Get(s.URL() + "/models")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(raw), `"id":"m"`) {
		t.Fatalf("models %s", raw)
	}
}

func TestCallArgsExpandAtAnswerTime(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("v", Reply{Calls: []Call{{Name: "use_environment", Args: `{"environment_id":"{{machine}}","other":"{{unset}}"}`}}})
	s.Set("machine", "m-123")
	_, body := post(t, s, false, user(Marker("v")))
	if !strings.Contains(body, `\"environment_id\":\"m-123\"`) || !strings.Contains(body, `{{unset}}`) {
		t.Fatalf("body %s", body)
	}
}

// chunks splits a streamed body into its data payloads.
func chunks(body string) []string {
	var out []string
	for _, line := range strings.Split(body, "\n") {
		if p, ok := strings.CutPrefix(line, "data: "); ok {
			out = append(out, p)
		}
	}
	return out
}

func TestReasoningAndFinishReason(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("r", Reply{Text: "one two three", Reasoning: "think", Chunks: 3, FinishReason: "length"},
		Reply{Text: "whole", Reasoning: "why", FinishReason: "length"})
	_, body := post(t, s, true, user(Marker("r")))
	got := chunks(body)
	// role, reasoning, three text chunks, finish, [DONE]
	if len(got) != 7 {
		t.Fatalf("chunks %q", got)
	}
	if !strings.Contains(got[1], `"reasoning_content":"think"`) || !strings.Contains(got[2], `"content":"one t"`) {
		t.Fatalf("order %q", got)
	}
	for i, c := range got[:5] {
		if !strings.Contains(c, `"finish_reason":null`) {
			t.Errorf("chunk %d carries a finish reason: %s", i, c)
		}
	}
	if !strings.Contains(got[5], `"finish_reason":"length"`) || got[6] != "[DONE]" {
		t.Fatalf("tail %q", got[5:])
	}
	_, whole := post(t, s, false, user(Marker("r")))
	if !strings.Contains(whole, `"reasoning_content":"why"`) || !strings.Contains(whole, `"finish_reason":"length"`) {
		t.Fatalf("whole %s", whole)
	}
}

func TestGateBeforeChunkK(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("k", Reply{Text: "one two three four five", Chunks: 5, Gate: "gk", GateAt: 3})
	reached, _ := s.Reached("gk")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, s.URL()+"/chat/completions",
		strings.NewReader(`{"model":"m","stream":true,"messages":[{"role":"user","content":"`+Marker("k")+`"}]}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("gate not reached")
	}
	buf := make([]byte, 4096)
	var seen strings.Builder
	for strings.Count(seen.String(), "data: ") < 4 {
		n, err := resp.Body.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		seen.Write(buf[:n])
	}
	got := chunks(seen.String())
	if len(got) != 4 || !strings.Contains(got[3], `"content":"ree f"`) {
		t.Fatalf("before the gate %q", got)
	}
	_ = s.Release("gk")
	rest, _ := io.ReadAll(resp.Body)
	if n := strings.Count(string(rest), `"content":`); n != 2 {
		t.Fatalf("after release %d text chunks: %s", n, rest)
	}
}

func TestToolsAreRecordedInOrder(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tool := func(name, desc string, params any) map[string]any {
		return map[string]any{"type": "function", "function": map[string]any{"name": name, "description": desc, "parameters": params}}
	}
	send := func(tools []any) {
		body, _ := json.Marshal(map[string]any{"model": "m", "messages": []any{user("hi")}, "tools": tools})
		resp, err := http.Post(s.URL()+"/chat/completions", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	send([]any{tool("Zeta", "last by name", map[string]any{"type": "object", "required": []any{"a"}}),
		tool("Alpha", "", nil)})
	send(nil)
	reqs := s.Requests()
	got := reqs[0].Tools
	if len(got) != 2 || got[0].Name != "Zeta" || got[0].Description != "last by name" || got[1].Name != "Alpha" {
		t.Fatalf("tools %+v", got)
	}
	if string(got[0].Parameters) != `{"required":["a"],"type":"object"}` || got[1].Parameters != nil {
		t.Errorf("parameters %s, %s", got[0].Parameters, got[1].Parameters)
	}
	if reqs[1].Tools != nil {
		t.Errorf("a request with no tools recorded %+v", reqs[1].Tools)
	}
	raw, _ := json.Marshal(reqs[1])
	if strings.Contains(string(raw), "tools") {
		t.Errorf("a request with no tools marshals a tools field: %s", raw)
	}
}

func TestStatusReplyCarriesRetryAfterAndItsOwnText(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("e", Reply{Status: 429, RetryAfter: "7"}, Reply{Status: 503}, Reply{Text: "fine"})
	send := func() (*http.Response, string) {
		body := `{"model":"m","stream":true,"messages":[{"role":"user","content":"` + Marker("e") + `"}]}`
		resp, err := http.Post(s.URL()+"/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp, string(raw)
	}
	resp, body := send()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "7" || !strings.Contains(body, `reply 0 answers 429`) {
		t.Fatalf("first: %d %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	resp, body = send()
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "" || !strings.Contains(body, `reply 1 answers 503`) {
		t.Fatalf("second: %d %q %s", resp.StatusCode, resp.Header.Get("Retry-After"), body)
	}
	if resp, body = send(); resp.StatusCode != 200 || !strings.Contains(body, `"content":"fine"`) {
		t.Fatalf("third: %d %s", resp.StatusCode, body)
	}
	got := s.Requests()
	if len(got) != 3 || got[0].Status != 429 || got[1].Status != 503 || got[2].Status != 200 {
		t.Fatalf("recorded %+v", got)
	}
}

func TestGateHoldsAStatusReplyBeforeItsError(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("g", Reply{Status: 503, Gate: "ge"})
	reached, _ := s.Reached("ge")
	done := make(chan int, 1)
	go func() {
		body := `{"model":"m","messages":[{"role":"user","content":"` + Marker("g") + `"}]}`
		resp, err := http.Post(s.URL()+"/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			done <- -1
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("gate not reached")
	}
	select {
	case code := <-done:
		t.Fatalf("answered %d before release", code)
	case <-time.After(100 * time.Millisecond):
	}
	if err := s.Release("ge"); err != nil {
		t.Fatal(err)
	}
	if code := <-done; code != 503 {
		t.Fatalf("status %d after release", code)
	}
}

func TestCutAfterEndsTheStreamWithoutFinishOrDone(t *testing.T) {
	s, err := Start("m")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Push("c", Reply{Text: "one two three", Chunks: 3, CutAfter: 2},
		Reply{Text: "all", CutAfter: 5}, Reply{Text: "whole", Chunks: 2})
	stream := func() (string, error) {
		body := `{"model":"m","stream":true,"messages":[{"role":"user","content":"` + Marker("c") + `"}]}`
		resp, err := http.Post(s.URL()+"/chat/completions", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		return string(raw), err
	}
	// Two of the three text chunks, then the connection drops: the client
	// sees an unexpected EOF, not a finished stream.
	raw, err := stream()
	if err == nil || strings.Count(raw, `"content":"`) != 3 || strings.Contains(raw, "[DONE]") || strings.Contains(raw, `"finish_reason":"stop"`) {
		t.Fatalf("cut after 2: err %v, body %q", err, raw)
	}
	// The role chunk has content "" and counts above; the two text chunks follow it.
	if !strings.Contains(raw, `"content":"one t"`) || !strings.Contains(raw, `"content":"wo th"`) || strings.Contains(raw, `"content":"ree"`) {
		t.Fatalf("cut after 2 chunks: %q", raw)
	}
	// A count past the last chunk cuts after all of them, before the finish.
	raw, err = stream()
	if err == nil || !strings.Contains(raw, `"content":"all"`) || strings.Contains(raw, "[DONE]") || strings.Contains(raw, `"finish_reason":"stop"`) {
		t.Fatalf("cut after all: err %v, body %q", err, raw)
	}
	// Without CutAfter the stream still ends as before.
	raw, err = stream()
	if err != nil || !strings.HasSuffix(raw, "data: [DONE]\n\n") {
		t.Fatalf("whole: err %v, body %q", err, raw)
	}
}

// The last session a scripted call can name is the one the newest tool
// result reports, as a model reads it; a request without one names none.
func TestLastSessionComesFromTheNewestToolResult(t *testing.T) {
	msgs := []Message{
		{Role: "tool", Text: "Wall time: 1.00s\nProcess running with session ID a-1\nOutput:"},
		{Role: "assistant", Text: "session ID not-a-result"},
		{Role: "tool", Text: "Wall time: 2.00s\nProcess running with session ID b-2\nOutput:"},
	}
	if got := lastSessionID(msgs); got != "b-2" {
		t.Fatalf("last session %q, want b-2", got)
	}
	if got := lastSessionID([]Message{{Role: "user", Text: "session ID x"}}); got != "" {
		t.Fatalf("a user message named a session: %q", got)
	}
}
