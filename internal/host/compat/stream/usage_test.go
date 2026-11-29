package stream

import (
	"testing"

	"github.com/mochyai/mochy/internal/runevent"
)

// Ports TestAGUIStreamEncoder_MessageUsageEvent: a round's message_usage
// carries eino's TokenUsage, the shape history keeps in response_meta.usage
// and the old client reads (prompt_tokens, completion_tokens,
// prompt_token_details.cached_tokens).
func TestMessageUsageOldShape(t *testing.T) {
	u := runevent.Usage{Input: 350, CacheRead: 300, CacheWrite: 40, Output: 12, Reasoning: 5, Total: 362}
	l := newLog(t).genStart(1, 0).openRound(1, "").
		custom(runevent.MessageUsageName, runevent.MessageUsage{MessageID: "msg_1", Usage: u}).
		seal(completed)
	fs, _ := serve(t, Fresh(), &follower{l: l})
	if got := types(fs); got != "RUN_STARTED message_usage#2 RUN_FINISHED" {
		t.Fatalf("frames %s", got)
	}
	v, _ := fs[1].ev["value"].(map[string]any)
	got, _ := v["usage"].(map[string]any)
	prompt, _ := got["prompt_token_details"].(map[string]any)
	completion, _ := got["completion_token_details"].(map[string]any)
	want := []struct {
		name string
		got  any
		want float64
	}{
		{"prompt_tokens", got["prompt_tokens"], 350},
		{"completion_tokens", got["completion_tokens"], 12},
		{"total_tokens", got["total_tokens"], 362},
		{"cached_tokens", prompt["cached_tokens"], 300},
		{"cache_write_tokens", prompt["cache_write_tokens"], 40},
		{"reasoning_tokens", completion["reasoning_tokens"], 5},
	}
	if v["message_id"] != "msg_1" || len(v) != 2 {
		t.Fatalf("value %v", v)
	}
	for _, w := range want {
		if w.got != w.want {
			t.Errorf("%s = %v, want %v (usage %v)", w.name, w.got, w.want, got)
		}
	}
}
