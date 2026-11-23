package domain

import (
	"math"
	"testing"
	"time"
)

// Old TestRetryBackoff: the waits double from 500ms to at most 32s, with up
// to a quarter more.
func TestRetryBackoff(t *testing.T) {
	for attempt, base := range map[int]time.Duration{1: 500 * time.Millisecond, 2: time.Second, 6: 16 * time.Second,
		7: 32 * time.Second, 10: 32 * time.Second, 64: 32 * time.Second,
		// No count, however absurd, gives a shorter or a longer wait.
		0: 500 * time.Millisecond, -5: 500 * time.Millisecond, math.MaxInt: 32 * time.Second, math.MinInt: 500 * time.Millisecond} {
		for range 50 {
			if d := DefaultRetryPolicy().Delay(attempt); d < base || d > base+base/4 {
				t.Fatalf("Backoff(%d) = %v, want %v..%v", attempt, d, base, base+base/4)
			}
		}
	}
}

// A channel gets ten retries; a suspect one under silent probing gets one
// quick retry, still capped by MaxRetries.
func TestRetryBudget(t *testing.T) {
	for _, c := range []struct {
		maxRetries int
		probing    bool
		want       int
	}{
		{MaxRetries, false, MaxRetries},
		{MaxRetries, true, SuspectRetries},
		{5, true, SuspectRetries},
		{0, true, 0},
	} {
		p := DefaultRetryPolicy()
		p.MaxRetries = c.maxRetries
		if got := p.Budget(c.probing); got != c.want {
			t.Fatalf("Budget(max=%d, probing=%v) = %d, want %d", c.maxRetries, c.probing, got, c.want)
		}
	}
}

// RouteCursor.Enter computes silent-probe eligibility once and derives Budget
// from it: a suspect candidate probes only while a healthy unspent alternative
// remains and the user did not explicitly choose it.
func TestRouteCursorEnterProbingAndBudget(t *testing.T) {
	now := time.Unix(1000, 0)
	cands := []Candidate{
		{Channel: "a", Upstream: "u1"},
		{Channel: "b", Upstream: "u2"},
	}
	for _, tc := range []struct {
		name        string
		failures    map[string]time.Time
		spent       map[string]bool
		chosen      bool
		wantProbing bool
		wantBudget  int
	}{
		{"healthy candidate", map[string]time.Time{}, map[string]bool{}, false, false, MaxRetries},
		{"suspect with healthy alternative", map[string]time.Time{"a|u1": now.Add(-time.Minute)}, map[string]bool{}, false, true, SuspectRetries},
		{"suspect with all alternatives suspect", map[string]time.Time{"a|u1": now.Add(-time.Minute), "b|u2": now.Add(-time.Minute)}, map[string]bool{}, false, false, MaxRetries},
		{"suspect with all alternatives spent", map[string]time.Time{"a|u1": now.Add(-time.Minute)}, map[string]bool{"b|u2": true}, false, false, MaxRetries},
		{"suspect explicitly chosen", map[string]time.Time{"a|u1": now.Add(-time.Minute)}, map[string]bool{}, true, false, MaxRetries},
		{"expired suspect mark", map[string]time.Time{"a|u1": now.Add(-SuspectWindow - time.Second)}, map[string]bool{}, false, false, MaxRetries},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cur := RouteCursor{
				Candidates: cands,
				Failures:   tc.failures,
				Spent:      tc.spent,
				Chosen:     tc.chosen,
				Policy:     DefaultRetryPolicy(),
			}
			cur.Enter(now)
			if cur.Probing != tc.wantProbing || cur.Budget != tc.wantBudget {
				t.Fatalf("Probing=%v Budget=%d, want %v/%d", cur.Probing, cur.Budget, tc.wantProbing, tc.wantBudget)
			}
		})
	}
}
