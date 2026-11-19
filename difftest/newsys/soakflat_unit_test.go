package newsys

import "testing"

// The replay budget is the rule the soak asserts: the deep branch may sit
// at most soakFlatReplayBudget statements a turn above a fresh one, and a
// lower difference is fine.
func TestReplayBudgetRejectsGrowth(t *testing.T) {
	if p := replayProblem(soakFlatReplayBudget-1.5, soakFlatReplayBudget); p != "" {
		t.Fatalf("a difference %.1f under the budget failed: %s", soakFlatReplayBudget-1.5, p)
	}
	if p := replayProblem(soakFlatReplayBudget+0.1, soakFlatReplayBudget); p == "" {
		t.Fatalf("a difference %.1f over the budget passed", soakFlatReplayBudget+0.1)
	}
	if p := replayProblem(-2, soakFlatReplayBudget); p != "" {
		t.Fatalf("a negative difference failed: %s", p)
	}
}

// A live execution, a pending inbox item or an unretired work row may not
// grow from the first window to the last; staying level or shrinking is
// what a soak that retired its work looks like.
func TestLiveRowsGrowthLineRejectsGrowth(t *testing.T) {
	if p := growthProblem("live executions", 0, 0); p != "" {
		t.Fatalf("no growth failed: %s", p)
	}
	if p := growthProblem("unretired work rows", 2, 1); p != "" {
		t.Fatalf("a shrinking count failed: %s", p)
	}
	if p := growthProblem("pending inbox items", 0, 1); p == "" {
		t.Fatal("a row grown from 0 to 1 passed the growth line")
	}
}

// A smoke run still has two windows, and the full run uses the 50-turn
// windows the audit names.
func TestFlatWindowLeavesTwoWindows(t *testing.T) {
	for _, c := range []struct {
		turns, want int
	}{{soakFlatTurns, soakFlatWindow}, {20, 10}, {5, 2}, {3, 1}, {1, 1}} {
		if got := flatWindow(c.turns); got != c.want {
			t.Errorf("%d turns: window %d, want %d", c.turns, got, c.want)
		}
	}
}
