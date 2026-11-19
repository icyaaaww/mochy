package fakeup

import (
	"encoding/json"
	"net/http"
)

// Usage is the token report a scripted reply carries. A reply without one
// reports nothing when streamed and the fixed 10/5/15 when not, as every
// recording was made.
type Usage struct{ Prompt, Completion int }

func (u Usage) wire() map[string]int {
	return map[string]int{"prompt_tokens": u.Prompt, "completion_tokens": u.Completion, "total_tokens": u.Prompt + u.Completion}
}

// wholeUsage is the usage member of a non-streamed body.
func (r Reply) wholeUsage() map[string]int {
	if r.Usage == nil {
		return map[string]int{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}
	}
	return r.Usage.wire()
}

// sendUsage writes the closing chunk a streaming client asks for with
// stream_options.include_usage: no choices, the usage alone. It is sent only
// for a reply that carries one.
func (r Reply) sendUsage(w http.ResponseWriter, flusher http.Flusher, model string) {
	if r.Usage == nil {
		return
	}
	b, _ := json.Marshal(map[string]any{"id": "fakeup", "object": "chat.completion.chunk", "created": 0, "model": model,
		"choices": []any{}, "usage": r.Usage.wire()})
	_, _ = w.Write(append(append([]byte("data: "), b...), '\n', '\n'))
	if flusher != nil {
		flusher.Flush()
	}
}
