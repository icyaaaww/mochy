//go:build darwin || linux

package wire

import (
	"testing"
	"time"
)

func agentChat(run, session, text string) map[string]any {
	b := map[string]any{"runId": run, "messages": []any{map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "text", "text": text}}}},
		"forwardedProps": map[string]any{"mode": "agent",
			"agent_config": map[string]any{"system_prompt": "parent instructions", "tools": []any{"agent"}, "skills": []any{}}}}
	if session != "" {
		b["sessionId"] = session
	}
	return b
}

func (s *oldStream) frames() <-chan frame {
	ch := make(chan frame, 64)
	go func() {
		defer close(ch)
		for f, ok := s.next(); ok; f, ok = s.next() {
			ch <- f
		}
	}()
	return ch
}

// awaitFrame reads ch through the first frame ok accepts; fs are the
// frames read, that one last.
func awaitFrame(t *testing.T, ch <-chan frame, what string, ok func(frame) bool) (fs []frame) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case f, open := <-ch:
			if !open {
				t.Fatalf("stream ended before %s: %v", what, types(fs))
			}
			fs = append(fs, f)
			if ok(f) {
				return fs
			}
		case <-deadline:
			t.Fatalf("no %s: %v", what, types(fs))
		}
	}
}
