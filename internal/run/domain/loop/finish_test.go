package loop

import "testing"

// A round's stop follows its finish reason's class: a cut at a length is
// StopLength, a filter or refusal StopFiltered, anything else, unknown
// words included, a finished turn.
func TestFinishStop(t *testing.T) {
	tests := []struct {
		reason string
		stop   StopReason
	}{
		{"", StopEndTurn},
		{"stop", StopEndTurn},
		{"STOP", StopEndTurn},
		{"tool_calls", StopEndTurn},
		{"pause_turn", StopEndTurn},
		{"something_new", StopEndTurn},
		{"length", StopLength},
		{"LENGTH", StopLength},
		{"max_tokens", StopLength},
		{"MAX_TOKENS", StopLength},
		{"model_context_window_exceeded", StopLength},
		{"content_filter", StopFiltered},
		{"Content_Filter", StopFiltered},
		{"safety", StopFiltered},
		{"SAFETY", StopFiltered},
		{"recitation", StopFiltered},
		{"refusal", StopFiltered},
	}
	for _, tt := range tests {
		if got := FinishStop(tt.reason); got != tt.stop {
			t.Errorf("FinishStop(%q) = %s, want %s", tt.reason, got, tt.stop)
		}
	}
}
