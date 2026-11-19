package fakeoai

import (
	"net/http"
	"testing"
)

const nonStream = `{"model":"m1","messages":[]}`

func TestScriptRepliesInOrder(t *testing.T) {
	down := Fail(http.StatusBadGateway, "upstream down")
	down.RetryAfter = "2" // sent whatever the status
	s := New(t,
		Text("first"),
		down,
		RateLimited("7"),
		Reply{Content: []string{"fo", "urth"}, Model: "m2"},
	)
	tests := []struct {
		status     int
		retryAfter string
		content    string
		model      string
		errMsg     string
		errType    string
	}{
		{status: 200, content: "first", model: "m1"},
		{status: 502, retryAfter: "2", errMsg: "upstream down", errType: "server_error"},
		{status: 429, retryAfter: "7", errMsg: "rate limited", errType: "invalid_request_error"},
		{status: 200, content: "fourth", model: "m2"},
		{status: 500, errMsg: "fakeoai: script exhausted", errType: "server_error"},
	}
	for i, tt := range tests {
		resp := post(t, s, nonStream, nil)
		if resp.StatusCode != tt.status {
			t.Fatalf("request %d: status %d, want %d", i, resp.StatusCode, tt.status)
		}
		if got := resp.Header.Get("Retry-After"); got != tt.retryAfter {
			t.Errorf("request %d: Retry-After %q, want %q", i, got, tt.retryAfter)
		}
		if tt.status != 200 {
			var e wireError
			decode(t, resp, &e)
			if e.Error.Message != tt.errMsg || e.Error.Type != tt.errType {
				t.Errorf("request %d: error %+v, want %q/%q", i, e.Error, tt.errMsg, tt.errType)
			}
			continue
		}
		var c wireCompletion
		decode(t, resp, &c)
		if c.Model != tt.model || *c.Choices[0].Message.Content != tt.content {
			t.Errorf("request %d: model %q content %q, want %q %q", i, c.Model, *c.Choices[0].Message.Content, tt.model, tt.content)
		}
	}
	if got := s.Pending(); got != 0 {
		t.Errorf("Pending = %d, want 0", got)
	}
}

func TestEnqueueExtendsScript(t *testing.T) {
	s := New(t)
	if got := post(t, s, nonStream, nil).StatusCode; got != 500 {
		t.Fatalf("empty script: status %d, want 500", got)
	}
	s.Enqueue(Text("late"))
	if got := s.Pending(); got != 1 {
		t.Fatalf("Pending = %d, want 1", got)
	}
	var c wireCompletion
	decode(t, post(t, s, nonStream, nil), &c)
	if got := *c.Choices[0].Message.Content; got != "late" {
		t.Errorf("content %q, want late", got)
	}
}

func TestNonStreamToolCallsAndUsage(t *testing.T) {
	s := New(t, Reply{
		Reasoning: []string{"th", "ink"},
		ToolCalls: []ToolCall{
			{ID: "call_1", Name: "shell", ArgPieces: []string{`{"cmd":`, `"ls"}`}},
			{ID: "call_2", Name: "read", Arguments: `{"path":"a"}`},
		},
		Usage: &Usage{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15, CachedTokens: 4, ReasoningTokens: 2},
	})
	var c wireCompletion
	decode(t, post(t, s, nonStream, nil), &c)
	ch := c.Choices[0]
	if *ch.FinishReason != "tool_calls" || ch.Message.ReasoningContent != "think" {
		t.Errorf("finish %q reasoning %q", *ch.FinishReason, ch.Message.ReasoningContent)
	}
	want := []wireToolCall{
		{ID: "call_1", Type: "function", Function: wireFunction{Name: "shell", Arguments: `{"cmd":"ls"}`}},
		{ID: "call_2", Type: "function", Function: wireFunction{Name: "read", Arguments: `{"path":"a"}`}},
	}
	if len(ch.Message.ToolCalls) != len(want) {
		t.Fatalf("tool calls %+v, want %+v", ch.Message.ToolCalls, want)
	}
	for i, w := range want {
		if got := ch.Message.ToolCalls[i]; got.ID != w.ID || got.Type != w.Type || got.Function != w.Function || got.Index != nil {
			t.Errorf("tool call %d: %+v, want %+v", i, got, w)
		}
	}
	u := c.Usage
	if u == nil || u.PromptTokens != 10 || u.CompletionTokens != 5 || u.TotalTokens != 15 ||
		u.PromptDetails.CachedTokens != 4 || u.CompletionDetails.ReasoningTokens != 2 {
		t.Errorf("usage %+v", u)
	}
}

func TestChatRequestsLeavesOutTheModelList(t *testing.T) {
	s := New(t, Text("a"))
	resp, err := s.Client().Get(s.URL() + "/models")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	post(t, s, nonStream, nil)
	if all, chat := s.Requests(), s.ChatRequests(); len(all) != 2 || len(chat) != 1 || chat[0].Path != "/v1/chat/completions" || string(chat[0].Body) != nonStream {
		t.Errorf("requests %d, chat requests %+v", len(all), chat)
	}
}

func TestRecordsRequests(t *testing.T) {
	s := New(t, Text("a"))
	post(t, s, nonStream, http.Header{"Authorization": {"Bearer real-key"}, "X-Trace": {"t1"}})
	reqs := s.Requests()
	if len(reqs) != 1 {
		t.Fatalf("got %d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.Method != "POST" || r.Path != "/v1/chat/completions" || string(r.Body) != nonStream {
		t.Errorf("request %s %s %q", r.Method, r.Path, r.Body)
	}
	if r.Header.Get("Authorization") != "Bearer real-key" || r.Header.Get("X-Trace") != "t1" {
		t.Errorf("headers %v", r.Header)
	}
	r.Header.Set("Authorization", "changed")
	if got := s.Requests()[0].Header.Get("Authorization"); got != "Bearer real-key" {
		t.Errorf("Requests leaked internal state: %q", got)
	}
}

func TestBadRouteAndBody(t *testing.T) {
	s := New(t, Text("unused"))
	resp, err := s.Client().Get(s.URL() + "/embeddings")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("unknown route: status %d, want 404", resp.StatusCode)
	}
	if got := post(t, s, "{", nil).StatusCode; got != 400 {
		t.Errorf("bad body: status %d, want 400", got)
	}
	if got := s.Pending(); got != 1 {
		t.Errorf("rejected requests consumed the script: Pending = %d", got)
	}
}
