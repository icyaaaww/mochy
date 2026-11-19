package load

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/difftest/pgwire"
)

// A serial workload sends every conversation in one lane, in schedule
// order; otherwise each conversation is a lane of its own.
func TestLanes(t *testing.T) {
	sched := Workload{Conversations: 3, Turns: 2, Pacing: Pacing{Chunks: 1}}.Schedule("")
	one := lanes(sched, true)
	if len(one) != 1 || len(one[0]) != 3 {
		t.Fatalf("serial: %d lanes", len(one))
	}
	for i, conv := range one[0] {
		if conv[0].Conv != i || len(conv) != 2 {
			t.Fatalf("serial lane: conversation %d is %d with %d turns", i, conv[0].Conv, len(conv))
		}
	}
	all := lanes(sched, false)
	if len(all) != 3 {
		t.Fatalf("at once: %d lanes, want 3", len(all))
	}
	for i, lane := range all {
		if len(lane) != 1 || lane[0][0].Conv != i {
			t.Fatalf("at once: lane %d holds %d conversations", i, len(lane))
		}
	}
}

// settle waits out work still on the wire and returns the counts it ended
// at; a wire that never goes quiet ends at the limit, not settled.
func TestSettle(t *testing.T) {
	const quiet, limit = 50 * time.Millisecond, time.Second
	t.Run("quiet from the start", func(t *testing.T) {
		begin := time.Now()
		c, ok := settle(func() pgwire.Counts { return pgwire.Counts{RoundTrips: 7, Statements: 5} }, quiet, limit)
		if !ok || c.RoundTrips != 7 || c.Statements != 5 {
			t.Fatalf("counts %+v, settled %v", c, ok)
		}
		if d := time.Since(begin); d < quiet || d > limit/2 {
			t.Fatalf("settled after %s, quiet is %s", d, quiet)
		}
	})
	t.Run("a tail after the turns", func(t *testing.T) {
		var n atomic.Int64
		var last atomic.Int64 // when the wire last moved, in UnixNano
		stop := time.Now().Add(200 * time.Millisecond)
		counts := func() pgwire.Counts {
			if now := time.Now(); now.Before(stop) {
				n.Add(1)
				last.Store(now.UnixNano())
			}
			return pgwire.Counts{RoundTrips: n.Load(), Statements: 2 * n.Load()}
		}
		c, ok := settle(counts, quiet, limit)
		if !ok {
			t.Fatal("not settled")
		}
		// The wire last moved at the last poll before stop, up to a poll
		// interval earlier: quiet counts from there.
		if d := time.Since(time.Unix(0, last.Load())); d < quiet {
			t.Fatalf("settled %s after the last round trip, quiet is %s", d, quiet)
		}
		if c.RoundTrips != n.Load() || c.Statements != 2*n.Load() {
			t.Fatalf("counts %+v, the wire ended at %d round trips", c, n.Load())
		}
	})
	t.Run("never quiet", func(t *testing.T) {
		var n atomic.Int64
		begin := time.Now()
		_, ok := settle(func() pgwire.Counts { return pgwire.Counts{RoundTrips: n.Add(1)} }, quiet, 200*time.Millisecond)
		if ok {
			t.Fatal("settled on a wire that never went quiet")
		}
		if d := time.Since(begin); d < 200*time.Millisecond || d > limit {
			t.Fatalf("gave up after %s, the limit is 200ms", d)
		}
	})
}
