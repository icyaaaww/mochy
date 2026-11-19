package load

import (
	"strings"
	"testing"
)

// A level over the acceptance line fails, one at it or under it does not;
// the line is read on the median over the level's runs.
func TestListSettleLine(t *testing.T) {
	level := func(system string, c int, p95 float64) Level {
		return Level{System: system, Conversations: c,
			Runs: []Metrics{{ListSamples: 64}},
			Summary: map[string]Spread{
				"list_settle_p95_ms": {Median: p95},
			}}
	}
	if got := ListSettleProblems([]Level{
		level("old", 64, ListSettleP95LimitMS),
		level("new", 64, ListSettleP95LimitMS-1),
	}); len(got) != 0 {
		t.Fatalf("at or under the line: %q", got)
	}
	got := ListSettleProblems([]Level{
		level("new", 64, ListSettleP95LimitMS+1),
		level("old", 8, 1),
	})
	if len(got) != 1 || !strings.Contains(got[0], "new at 64 conversations") || !strings.Contains(got[0], "over the") {
		t.Fatalf("over the line: %q", got)
	}
}

// A level with no runs, or runs that measured no list-settle delay, is a
// problem of its own rather than a silent pass.
func TestListSettleNeedsSamples(t *testing.T) {
	got := ListSettleProblems([]Level{
		{System: "old", Conversations: 8},
		{System: "new", Conversations: 8, Runs: []Metrics{{ListSamples: 0}},
			Summary: map[string]Spread{"list_settle_p95_ms": {Median: 1}}},
	})
	if len(got) != 2 {
		t.Fatalf("0 samples: %q, want two problems", got)
	}
	for _, p := range got {
		if !strings.Contains(p, "0 samples") {
			t.Errorf("problem %q does not say 0 samples", p)
		}
	}
}
