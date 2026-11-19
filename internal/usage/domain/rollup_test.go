package domain

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func TestRollupKeys(t *testing.T) {
	hour := time.Date(2026, 10, 30, 12, 0, 0, 0, time.UTC)
	child := validAttr()
	child.Lineage = Lineage{RunID: "r2", RootRunID: "r1", ParentRunID: "r1"}
	bare := validAttr()
	bare.TreeID, bare.BranchID, bare.Lineage = "", "", Lineage{}
	tests := []struct {
		name string
		a    Attribution
		want []RollupKey
	}{
		{"root run in tree", validAttr(), []RollupKey{
			{View: ViewOwnerHourly, Owner: "o1", Hour: hour, CatalogModelID: "m1", ChannelID: "c1"},
			{View: ViewTree, Owner: "o1", TreeID: "t1", CatalogModelID: "m1"},
			{View: ViewRun, Owner: "o1", RunID: "r1", Scope: ScopeSelf},
			{View: ViewRun, Owner: "o1", RunID: "r1", Scope: ScopeLineage},
		}},
		{"child run", child, []RollupKey{
			{View: ViewOwnerHourly, Owner: "o1", Hour: hour, CatalogModelID: "m1", ChannelID: "c1"},
			{View: ViewTree, Owner: "o1", TreeID: "t1", CatalogModelID: "m1"},
			{View: ViewRun, Owner: "o1", RunID: "r2", Scope: ScopeSelf, ParentRunID: "r1"},
			{View: ViewRun, Owner: "o1", RunID: "r1", Scope: ScopeLineage},
		}},
		{"no tree no run", bare, []RollupKey{
			{View: ViewOwnerHourly, Owner: "o1", Hour: hour, CatalogModelID: "m1", ChannelID: "c1"},
		}},
	}
	for _, tt := range tests {
		got := RollupKeys(tt.a, t0)
		if fmt.Sprint(got) != fmt.Sprint(tt.want) {
			t.Errorf("%s:\n got %v\nwant %v", tt.name, got, tt.want)
		}
	}
}

type row struct {
	c   Counts
	tok Tokens
}

func randomUsage(rng *rand.Rand) TokenUsage {
	if rng.IntN(3) == 0 {
		return TokenUsage{}
	}
	n := func() int64 { return rng.Int64N(100) }
	return TokenUsage{Known: true, Input: n(), CachedInput: n(), CacheWrite: n(), Output: n(), Reasoning: n()}
}

// Applying every delta of any legal command sequence keeps each row
// non-negative and ends equal to the rows recomputed from final states.
func TestRollupDeltasProperty(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	outcomes := []Outcome{OutcomeCompleted, OutcomeFailed, OutcomeCancelled}
	for round := range 300 {
		rows := map[RollupKey]row{}
		apply := func(ds []RollupDelta) {
			for _, d := range ds {
				r := rows[d.Key]
				rows[d.Key] = row{r.c.Add(d.Counts), r.tok.Add(d.Tokens)}
			}
			for k, r := range rows {
				c, x := r.c, r.tok
				for _, v := range []int64{c.Open, c.Interrupted, c.Completed, c.Failed, c.Cancelled,
					x.Input, x.CachedInput, x.CacheWrite, x.Output, x.Reasoning} {
					if v < 0 {
						t.Fatalf("round %d: negative row %v = %+v", round, k, r)
					}
				}
			}
		}
		var recs []*UsageRecord
		for i := range 1 + rng.IntN(4) {
			a := validAttr()
			a.AttemptID = AttemptIDOf(kernel.LeaseRef{Key: "k", Gen: int64(rng.IntN(2))})
			if i%2 == 1 {
				a.Lineage = Lineage{RunID: "r2", RootRunID: "r1", ParentRunID: "r1"}
			}
			r, ch, err := Begin(RequestID(fmt.Sprint("q", i)), a, t0.Add(time.Duration(rng.IntN(3))*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			apply(RollupDeltas(ch.Transition))
			recs = append(recs, r)
		}
		for range rng.IntN(8) {
			r := recs[rng.IntN(len(recs))]
			var ch Change
			var changed bool
			if rng.IntN(2) == 0 {
				ch, changed, _ = r.Interrupt(r.Attribution().AttemptID, t0)
			} else {
				ch, changed, _ = r.Finish(Finish{outcomes[rng.IntN(3)], randomUsage(rng)}, t0)
			}
			if changed {
				apply(RollupDeltas(ch.Transition))
			}
		}
		want := map[RollupKey]row{}
		for _, r := range recs {
			s := r.Snapshot()
			for _, d := range RollupDeltas(Transition{To: State{s.Status, s.Usage}, Attribution: s.Attribution, StartedAt: s.StartedAt}) {
				w := want[d.Key]
				want[d.Key] = row{w.c.Add(d.Counts), w.tok.Add(d.Tokens)}
			}
		}
		for k, r := range rows {
			if r != want[k] {
				t.Fatalf("round %d: row %v = %+v, want %+v", round, k, r, want[k])
			}
		}
		if len(rows) != len(want) {
			t.Fatalf("round %d: %d rows, want %d", round, len(rows), len(want))
		}
	}
}
