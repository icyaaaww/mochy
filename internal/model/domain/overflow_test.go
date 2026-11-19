package domain

import "testing"

// Ports TestIsContextOverflow: verbatim provider errors (2026-10-09, request
// ids elided) classify as a context overflow; the negatives do not. The old
// "claude output fit" negative is not here: the server fits max_tokens before the
// classifier (model/app/fitoutput.go), so that text only reaches it when
// what the window leaves is too small, and then it is an overflow (the
// "anthropic window full" row of TestClassifyHTTP).
func TestContextOverflowSamples(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"tokencheap anthropic claude-haiku-4-5", `{"error":{"type":"<nil>","message":"Context window is full. Reduce conversation history, system prompt, or tools. ([rid]) ([rid])"},"type":"error"}`, true},
		{"tokencheap chat deepseek-v4.1-flash", `message: input token limit is 1048576`, true},
		{"tokencheap chat kimi-k3", `message: Range of input length should be [1, 1048576]`, true},
		{"tokencheap chat grok-4.7", `invalid-argument · Failed to start sampling: [input_too_large] The prompt is too long for this model's context window (2110278 tokens > 500000 tokens)`, true},
		{"tokencheap responses gpt-5.6-terra", `{"message":"context_length_exceeded · invalid_request_error · Your input exceeds the context window of this model. Please adjust your input and try again.","type":"upstream_error","param":"","code":null}`, true},
		{"tokencheap responses gpt-5.6-terra stream", `{"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model. Please adjust your input and try again.","param":"input"}`, true},
		{"tokencheap responses curl", `{"error":{"message":"Context window is full. Reduce conversation history, system prompt, or tools.","type":"invalid_request_error","param":"","code":null}}`, true},
		{"tokencheap responses gemini-3.8-flash", `{"error":{"message":"The input token count exceeds the maximum number of tokens allowed 1048576. ([rid])","type":"upstream_error","param":"","code":400}}`, true},
		{"deepseek official deepseek-chat", `message: This model's maximum context length is 1048576 tokens. However, you requested 2270177 tokens (2270177 in the messages, 0 in the completion). Please reduce the length of the messages or completion. ([rid])`, true},
		{"openrouter", `{"error":{"message":"This endpoint's maximum context length is 205000 tokens. However, you requested about 205033 tokens (3870 of text input, 201163 in the output). Please reduce the length of either one, or use the \"middle-out\" transform to compress your prompt automatically.","code":400}}`, true},
		{"anthropic official", `{"type":"error","error":{"type":"invalid_request_error","message":"prompt is too long: 210000 tokens > 200000 maximum"}}`, true},
		{"rate limit", `{"error":{"message":"Rate limit reached for requests"}}`, false},
		{"auth", `{"error":{"message":"Invalid API key provided"}}`, false},
		{"output limit", `{"error":{"message":"max_tokens: 200000 > 131072, which is the maximum allowed number of output tokens"}}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyHTTP(400, "", []byte(tt.body), false) == FailContextOverflow; got != tt.want {
				t.Fatalf("overflow = %t, want %t", got, tt.want)
			}
		})
	}
	// The stream sample arrives after a 200 head, as the error the stream
	// broke with, wrapped as the client reports it.
	stream := `failed to read stream: received error while streaming: {"type":"invalid_request_error","code":"context_length_exceeded","message":"Your input exceeds the context window of this model. Please adjust your input and try again.","param":"input"}`
	if got := ClassifyHTTP(200, "", []byte(stream), false); got != FailContextOverflow {
		t.Fatalf("stream overflow after a 200 head = %s", got)
	}
}
