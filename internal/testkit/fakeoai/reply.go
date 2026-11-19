package fakeoai

import "strings"

// Reply scripts the answer to one /chat/completions request. Whether it is
// sent as SSE or as one JSON body follows the request's "stream" field.
//
// A non-zero Status turns the reply into an error response: the body is an
// OpenAI error object carrying ErrorMessage, and RetryAfter, when set, is sent
// verbatim as the Retry-After header. All other fields are then ignored.
type Reply struct {
	Status       int
	RetryAfter   string
	ErrorMessage string

	// Model is echoed in the response; empty means the requested model.
	Model     string
	Content   []string // each piece is one stream chunk; joined when not streaming
	Reasoning []string // sent as reasoning_content, before Content
	ToolCalls []ToolCall
	// FinishReason defaults to "tool_calls" when ToolCalls is set, else "stop".
	FinishReason string
	// Usage, when set, is sent as the final chunk with empty choices when
	// streaming, and as the "usage" field otherwise.
	Usage *Usage

	// HoldBefore stops a stream before the chunk with that index until the
	// gate is released; index len(chunks) holds before [DONE]. For a
	// non-streaming or error reply any index holds before the body.
	Hold       *Gate
	HoldBefore int

	// CutAfter, when positive, drops the connection after that many stream
	// chunks (at most all of them) without sending [DONE]. It does not apply
	// to non-streaming replies.
	CutAfter int

	// Inject, when not empty, is sent verbatim as the data of one extra SSE
	// event before the chunk with index InjectBefore (len(chunks) puts it
	// before [DONE]); the stream then goes on as scripted. MalformedChunk is
	// a ready-made value. Streaming replies only.
	Inject       string
	InjectBefore int
}

// MalformedChunk is an Inject value that is not valid JSON.
const MalformedChunk = `{"id":"chatcmpl-broken","choices":[{"delta":{"content":"unterminated`

// Times returns n copies of r, for a script such as 503 three times then a
// success: append(Times(3, Fail(503, "busy")), Text("ok")).
func Times(n int, r Reply) []Reply {
	out := make([]Reply, n)
	for i := range out {
		out[i] = r
	}
	return out
}

// ToolCall is one function call in a reply. Arguments are split into
// ArgPieces when streaming; a nil ArgPieces sends Arguments in one chunk.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
	ArgPieces []string
}

// Usage is sent verbatim as the OpenAI usage object; CachedTokens and
// ReasoningTokens go into prompt_tokens_details and completion_tokens_details.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
	CachedTokens     int
	ReasoningTokens  int
}

// Text is a shorthand for a plain successful reply.
func Text(pieces ...string) Reply { return Reply{Content: pieces} }

// Fail is a shorthand for an error reply.
func Fail(status int, message string) Reply {
	return Reply{Status: status, ErrorMessage: message}
}

// RateLimited is a shorthand for a 429 with Retry-After.
func RateLimited(retryAfter string) Reply {
	return Reply{Status: 429, RetryAfter: retryAfter, ErrorMessage: "rate limited"}
}

func (r Reply) finishReason() string {
	switch {
	case r.FinishReason != "":
		return r.FinishReason
	case len(r.ToolCalls) > 0:
		return "tool_calls"
	}
	return "stop"
}

func (tc ToolCall) pieces() []string {
	if tc.ArgPieces != nil {
		return tc.ArgPieces
	}
	return []string{tc.Arguments}
}

func (tc ToolCall) fullArguments() string {
	if tc.ArgPieces == nil {
		return tc.Arguments
	}
	return strings.Join(tc.ArgPieces, "")
}
