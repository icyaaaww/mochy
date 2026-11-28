package protocol

import "testing"

// Old TestClaudeMaxOutputTokens (code:model#53).
func TestClaudeMaxOutputTokens(t *testing.T) {
	for name, want := range map[string]int{
		"claude-opus-4-0":            32_000,
		"claude-opus-4-1-20250805":   32_000,
		"claude-sonnet-4-20250514":   64_000,
		"claude-sonnet-4-5":          64_000,
		"claude-haiku-4-5-20251001":  64_000,
		"claude-opus-4-5":            64_000,
		"claude-3-7-sonnet-latest":   64_000,
		"claude-3-5-haiku-20241022":  8192,
		"claude-3-opus-20240229":     4096,
		"claude-opus-4-6":            128_000,
		"claude-sonnet-4.6":          128_000,
		"anthropic/claude-opus-5-5":  128_000,
		"claude-fable-5-1":           128_000,
		"some-proxy-alias":           128_000,
		"us.anthropic.claude-opus-4": 32_000,
	} {
		if got := claudeMaxOutputTokens(name); got != want {
			t.Errorf("%s: got %d want %d", name, got, want)
		}
	}
}
