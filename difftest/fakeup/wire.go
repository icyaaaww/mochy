package fakeup

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// comparable keeps role, text and tool calls; system prompts are the
// backend's own configuration and are left out. The request's tool
// definitions are kept apart, in Request.Tools.
func comparable(in []wireMessage) []Message {
	out := make([]Message, 0, len(in))
	for _, m := range in {
		if m.Role == "system" || m.Role == "developer" {
			continue
		}
		msg := Message{Role: m.Role, Text: textOf(m.Content), Images: imagesOf(m.Content), ToolCallID: m.ToolCallID}
		for _, c := range m.ToolCalls {
			msg.ToolCalls = append(msg.ToolCalls, Call{ID: c.ID, Name: c.Function.Name, Args: c.Function.Arguments})
		}
		out = append(out, msg)
	}
	return out
}

// tools keeps every definition in order; a schema of null counts as none.
func tools(in []wireTool) []Tool {
	var out []Tool
	for _, t := range in {
		params := t.Function.Parameters
		if string(params) == "null" {
			params = nil
		}
		out = append(out, Tool{Name: t.Function.Name, Description: t.Function.Description, Parameters: params})
	}
	return out
}

func textOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

func imagesOf(raw json.RawMessage) []string {
	var parts []struct {
		ImageURL struct {
			URL string `json:"url"`
		} `json:"image_url"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return nil
	}
	var out []string
	for _, p := range parts {
		if p.ImageURL.URL != "" {
			out = append(out, p.ImageURL.URL)
		}
	}
	return out
}

func (s *Server) whole(w http.ResponseWriter, r *http.Request, reply Reply, id int) {
	if !s.hold(r, reply.Gate) {
		return
	}
	msg := map[string]any{"role": "assistant", "content": reply.Text}
	if reply.Reasoning != "" {
		msg["reasoning_content"] = reply.Reasoning
	}
	if len(reply.Calls) > 0 {
		msg["tool_calls"] = wireCalls(reply.Calls, false)
	}
	finish := reply.finish()
	s.sent(id)
	writeJSON(w, http.StatusOK, map[string]any{"id": "fakeup", "object": "chat.completion", "created": 0, "model": s.model,
		"choices": []any{map[string]any{"index": 0, "message": msg, "finish_reason": finish}},
		"usage":   reply.wholeUsage()})
}

// stream sends the role chunk, the reasoning, the text chunks, then the
// tool calls, and the finish reason on the last chunk. With a gate, it holds
// before chunk GateAt (0 is the first text chunk; reasoning is not counted).
// Each content chunk's send time is recorded on request id just before it
// is written: stamped after the write, a client could read the chunk first.
func (s *Server) stream(w http.ResponseWriter, r *http.Request, reply Reply, id int) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	send := func(delta map[string]any, finish any) {
		b, _ := json.Marshal(map[string]any{"id": "fakeup", "object": "chat.completion.chunk", "created": 0, "model": s.model,
			"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
		_, _ = w.Write(append(append([]byte("data: "), b...), '\n', '\n'))
		if flusher != nil {
			flusher.Flush()
		}
	}
	send(map[string]any{"role": "assistant", "content": ""}, nil)
	if reply.Reasoning != "" {
		send(map[string]any{"reasoning_content": reply.Reasoning}, nil)
	}
	var chunks []map[string]any
	for _, t := range split(reply.Text, reply.Chunks) {
		chunks = append(chunks, map[string]any{"content": t})
	}
	for _, c := range wireCalls(reply.Calls, true) {
		chunks = append(chunks, map[string]any{"tool_calls": []any{c}})
	}
	for i, c := range chunks {
		if i > 0 && !pause(r, reply.Interval) {
			return
		}
		if reply.Gate != "" && i == reply.GateAt && !s.hold(r, reply.Gate) {
			return
		}
		if reply.CutAfter > 0 && i == reply.CutAfter {
			panic(http.ErrAbortHandler)
		}
		s.sent(id)
		send(c, nil)
	}
	if reply.CutAfter > 0 {
		panic(http.ErrAbortHandler)
	}
	if reply.Gate != "" && reply.GateAt >= len(chunks) && !s.hold(r, reply.Gate) {
		return
	}
	send(map[string]any{}, reply.finish())
	reply.sendUsage(w, flusher, s.model)
	_, _ = w.Write([]byte("data: [DONE]\n\n"))
}

// Paced is the time a streamed reply spends in Delay and Interval: the
// model time a load run subtracts from a turn's latency.
func (r Reply) Paced() time.Duration {
	n := len(split(r.Text, r.Chunks)) + len(r.Calls)
	return r.Delay + r.Interval*time.Duration(max(n-1, 0))
}

// pause waits d; false means the client went away first.
func pause(r *http.Request, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	select {
	case <-time.After(d):
		return true
	case <-r.Context().Done():
		return false
	}
}

func (r Reply) finish() string {
	switch {
	case r.FinishReason != "":
		return r.FinishReason
	case len(r.Calls) > 0:
		return "tool_calls"
	}
	return "stop"
}

// hold waits at gate name; false means the client went away first.
func (s *Server) hold(r *http.Request, name string) bool {
	if name == "" {
		return true
	}
	s.mu.Lock()
	g := s.gateLocked(name)
	s.mu.Unlock()
	g.reach()
	select {
	case <-g.released:
		return true
	case <-r.Context().Done():
		return false
	}
}

func split(text string, n int) []string {
	if text == "" {
		return nil
	}
	if n <= 1 {
		return []string{text}
	}
	runes := []rune(text)
	size := (len(runes) + n - 1) / n
	var out []string
	for i := 0; i < len(runes); i += size {
		out = append(out, string(runes[i:min(i+size, len(runes))]))
	}
	return out
}

func wireCalls(calls []Call, indexed bool) []map[string]any {
	out := make([]map[string]any, 0, len(calls))
	for i, c := range calls {
		m := map[string]any{"id": c.ID, "type": "function", "function": map[string]any{"name": c.Name, "arguments": c.Args}}
		if indexed {
			m["index"] = i
		}
		out = append(out, m)
	}
	return out
}

func errorBody(msg string) map[string]any {
	return map[string]any{"error": map[string]any{"message": msg, "type": "server_error"}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
