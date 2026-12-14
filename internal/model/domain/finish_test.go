package domain

import "testing"

// A finish reason's class ignores case and surrounding space; only the
// known cut-short words are incomplete, so empty, STOP and any word not
// in the vocabulary are complete.
func TestClassifyFinish(t *testing.T) {
	tests := []struct {
		reason string
		want   FinishClass
	}{
		{"", FinishComplete},
		{"stop", FinishComplete},
		{"STOP", FinishComplete},
		{"tool_calls", FinishComplete},
		{"pause_turn", FinishComplete},
		{"something_new", FinishComplete},
		{"IMAGE_SAFETY", FinishComplete},
		{"length", FinishTruncated},
		{"LENGTH", FinishTruncated},
		{" length ", FinishTruncated},
		{"max_tokens", FinishTruncated},
		{"MAX_TOKENS", FinishTruncated},
		{"model_context_window_exceeded", FinishWindow},
		{"content_filter", FinishStoppedEarly},
		{"Content_Filter", FinishStoppedEarly},
		{"safety", FinishStoppedEarly},
		{"SAFETY", FinishStoppedEarly},
		{"\tSAFETY\n", FinishStoppedEarly},
		{"recitation", FinishStoppedEarly},
		{"refusal", FinishStoppedEarly},
		{"blocklist", FinishStoppedEarly},
		{"PROHIBITED_CONTENT", FinishStoppedEarly},
		{"spii", FinishStoppedEarly},
	}
	for _, tt := range tests {
		if got := ClassifyFinish(tt.reason); got != tt.want {
			t.Errorf("ClassifyFinish(%q) = %v, want %v", tt.reason, got, tt.want)
		}
	}
}

// Only a cut at the token limit or the context window is a cut at length.
func TestCutAtLength(t *testing.T) {
	for c, want := range map[FinishClass]bool{
		FinishComplete: false, FinishTruncated: true, FinishWindow: true, FinishStoppedEarly: false,
	} {
		if got := c.CutAtLength(); got != want {
			t.Errorf("%v.CutAtLength() = %t, want %t", c, got, want)
		}
	}
}
