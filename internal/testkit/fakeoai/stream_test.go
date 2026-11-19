package fakeoai

import (
	"net/http"
	"testing"
)

const streamBody = `{"model":"m1","stream":true,"stream_options":{"include_usage":true}}`

func TestStreamChunksInOrder(t *testing.T) {
	s := New(t, Reply{
		Reasoning: []string{"r1"},
		Content:   []string{"Hel", "lo"},
		ToolCalls: []ToolCall{{ID: "call_1", Name: "shell", ArgPieces: []string{`{"cmd":`, `"ls"}`}}},
		Usage:     &Usage{PromptTokens: 3, CompletionTokens: 4, TotalTokens: 7},
	})
	resp := post(t, s, streamBody, nil)
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type %q", ct)
	}
	data, err := newSSE(resp.Body).readAll()
	if err != nil {
		t.Fatal(err)
	}
	// role, r1, Hel, lo, two tool-call pieces, finish, usage, [DONE]
	if len(data) != 9 || data[8] != "[DONE]" {
		t.Fatalf("got %d events %q", len(data), data)
	}
	if d := deltaOf(t, data[0]); d.Role != "assistant" {
		t.Errorf("first delta %+v, want role", d)
	}
	if d := deltaOf(t, data[1]); d.ReasoningContent != "r1" {
		t.Errorf("reasoning delta %+v", d)
	}
	for i, want := range []string{"Hel", "lo"} {
		if d := deltaOf(t, data[2+i]); d.Content == nil || *d.Content != want {
			t.Errorf("content delta %d: %+v, want %q", i, d, want)
		}
	}
	first, second := deltaOf(t, data[4]).ToolCalls[0], deltaOf(t, data[5]).ToolCalls[0]
	if *first.Index != 0 || first.ID != "call_1" || first.Type != "function" ||
		first.Function.Name != "shell" || first.Function.Arguments != `{"cmd":` {
		t.Errorf("first tool chunk %+v", first)
	}
	if *second.Index != 0 || second.ID != "" || second.Function.Name != "" || second.Function.Arguments != `"ls"}` {
		t.Errorf("second tool chunk %+v", second)
	}
	if c := chunkOf(t, data[6]); *c.Choices[0].FinishReason != "tool_calls" || c.Usage != nil {
		t.Errorf("finish chunk %+v", c)
	}
	if c := chunkOf(t, data[7]); len(c.Choices) != 0 || c.Usage == nil || c.Usage.TotalTokens != 7 {
		t.Errorf("usage chunk %q", data[7])
	}
	if c := chunkOf(t, data[2]); c.ID != "chatcmpl-fake-1" || c.Object != "chat.completion.chunk" || c.Model != "m1" {
		t.Errorf("chunk envelope %+v", c)
	}
}

func TestStreamWithoutUsage(t *testing.T) {
	s := New(t, Text("hi"))
	data, err := newSSE(post(t, s, streamBody, nil).Body).readAll()
	if err != nil {
		t.Fatal(err)
	}
	// role, hi, finish, [DONE]
	if len(data) != 4 || *chunkOf(t, data[2]).Choices[0].FinishReason != "stop" {
		t.Fatalf("events %q", data)
	}
}

func TestStreamCut(t *testing.T) {
	tests := []struct {
		name     string
		cutAfter int
		want     int
	}{
		{"mid stream", 2, 2},
		{"after every chunk but before DONE", 100, 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New(t, Reply{Content: []string{"a", "b"}, CutAfter: tt.cutAfter})
			data, err := newSSE(post(t, s, streamBody, nil).Body).readAll()
			if err == nil {
				t.Fatalf("stream ended cleanly with %q, want a read error", data)
			}
			if len(data) != tt.want {
				t.Fatalf("got %d events before the cut, want %d: %q", len(data), tt.want, data)
			}
			for _, d := range data {
				if d == "[DONE]" {
					t.Fatal("cut stream sent [DONE]")
				}
			}
		})
	}
}

func TestStreamError(t *testing.T) {
	s := New(t, Fail(http.StatusServiceUnavailable, "overloaded"))
	resp := post(t, s, streamBody, nil)
	if resp.StatusCode != 503 || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("status %d content type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}
