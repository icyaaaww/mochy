package httpapi

import (
	"testing"

	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// A run's outcome is its root's; the API keeps the kinds it had before
// the run state moved onto the root.
func TestOutcomeOf(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		o    execdomain.Outcome
		want outcomeJSON
	}{
		{"completed", domain.Completed(), outcomeJSON{Kind: "completed"}},
		{"stopped", domain.Stopped(), outcomeJSON{Kind: "stopped"}},
		{"stopped with its reason", execdomain.Outcome{Status: execdomain.Cancelled, Reason: "user_stop"}, outcomeJSON{Kind: "stopped"}},
		{"budget", domain.BudgetExhausted(), outcomeJSON{Kind: "budget_exhausted"}},
		{"failed", domain.Failed(runevent.FailureAuth), outcomeJSON{Kind: "failed", Failure: "auth"}},
		{"timed out", execdomain.TimedOutOutcome("attempt timed out"), outcomeJSON{Kind: "failed", Failure: string(runevent.FailureInternal)}},
		{"interrupted", execdomain.InterruptedOutcome("gone"), outcomeJSON{Kind: "failed", Failure: string(runevent.FailureInterrupted)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := *outcomeOf(tt.o); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
