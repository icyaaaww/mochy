package loop

import "testing"

func TestClassifyFinish(t *testing.T) {
	tests := []struct {
		reason string
		want   FinishClass
		stop   StopReason
	}{
		{"", FinishComplete, StopEndTurn},
		{"stop", FinishComplete, StopEndTurn},
		{"STOP", FinishComplete, StopEndTurn},
		{"tool_calls", FinishComplete, StopEndTurn},
		{"pause_turn", FinishComplete, StopEndTurn},
		{"something_new", FinishComplete, StopEndTurn},
		{"length", FinishTruncated, StopLength},
		{"LENGTH", FinishTruncated, StopLength},
		{"max_tokens", FinishTruncated, StopLength},
		{"MAX_TOKENS", FinishTruncated, StopLength},
		{"model_context_window_exceeded", FinishWindow, StopLength},
		{"content_filter", FinishStoppedEarly, StopFiltered},
		{"Content_Filter", FinishStoppedEarly, StopFiltered},
		{"safety", FinishStoppedEarly, StopFiltered},
		{"SAFETY", FinishStoppedEarly, StopFiltered},
		{"recitation", FinishStoppedEarly, StopFiltered},
		{"refusal", FinishStoppedEarly, StopFiltered},
	}
	for _, tt := range tests {
		c := ClassifyFinish(tt.reason)
		if c != tt.want || c.Stop() != tt.stop {
			t.Errorf("ClassifyFinish(%q) = %v (stop %s), want %v (stop %s)", tt.reason, c, c.Stop(), tt.want, tt.stop)
		}
	}
}
