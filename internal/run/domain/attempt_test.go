package domain

import (
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
)

func TestPlanAttempt(t *testing.T) {
	tests := []struct {
		state execdomain.State
		want  AttemptPlan
	}{
		{execdomain.StateLive, AttemptDrive},
		{execdomain.StateStopping, AttemptEndStopped},
		{execdomain.StateEnded, AttemptDone},
		{execdomain.StateDelivered, AttemptDone},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			if got := PlanAttempt(Record{State: tt.state}); got != tt.want {
				t.Fatalf("got %s, want %s", got, tt.want)
			}
		})
	}
}
