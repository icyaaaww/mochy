package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execenv"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var toolReach = domain.Reach{Owner: owner, Tree: tree}

func TestStopVoidsAnItemThatNeverStarted(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		itemID := f.item(m.ID).ID()
		before := f.version(tree)
		f.to(start.Add(time.Minute))
		got, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status() != string(domain.EndCancelled) || !got.EndedAt.Equal(start.Add(time.Minute)) {
			t.Fatalf("stopped %s at %v", got.Status(), got.EndedAt)
		}
		it, _, err := f.work.Get(f.ctx(), workapp.RefID(itemID))
		if err != nil || it.State() != workdomain.Cancelled {
			t.Fatalf("item %v: %v, want voided", it.State(), err)
		}
		if f.row(m.ID).EndReason != domain.EndCancelled {
			t.Fatal("the void's Terminal hook rewrote the stopped monitor")
		}
		if f.version(tree) == before {
			t.Fatal("stop did not move the list version")
		}
	})
}

func TestStopWakesAStartedItemToClose(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		first := m.NextAt
		f.fireAt(m.ID)
		next := f.row(m.ID).NextAt
		f.to(first.Add(10 * time.Second))
		if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
			t.Fatal(err)
		}
		if it := f.item(m.ID); it.State() != workdomain.Scheduled || !it.Due().Equal(f.clock.Now()) {
			t.Fatalf("item %v due %v, want woken to now", it.State(), it.Due())
		}
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		f.noLiveItem(m.ID)
		calls := f.world.calls()
		for _, k := range []string{"release " + string(tick(m, first)), "release " + string(tick(m, next))} {
			if !slices.Contains(calls, k) {
				t.Fatalf("closing did not %s: %v", k, calls)
			}
		}
		if f.world.records() != 0 {
			t.Fatalf("%d process records left after the close", f.world.records())
		}
	})
}

func TestStopOfAnEndedMonitorLeavesItsWork(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", once(start.Add(time.Minute), "")))
		f.fireAt(m.ID)
		due := f.item(m.ID).Due()
		got, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
		if err != nil || got.Status() != string(domain.EndDone) {
			t.Fatalf("stop of a done monitor: %s %v", got.Status(), err)
		}
		if it := f.item(m.ID); it.State() != workdomain.Scheduled || !it.Due().Equal(due) {
			t.Fatalf("item %v due %v moved", it.State(), it.Due())
		}
		again, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
		if err != nil || again.Status() != string(domain.EndDone) {
			t.Fatalf("a repeated stop: %s %v", again.Status(), err)
		}
	})
}

func TestStopOutsideItsReachIsNotFound(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.subAgent("t2", "b2")
		in := f.in("s1", every(everyTenMin, ""))
		in.Branch, in.Tree = "b2", "t2"
		m := f.create(in)
		for _, r := range []domain.Reach{
			{Owner: "o2", Tree: "t2"},
			{Owner: owner, Tree: tree},
			{Owner: owner, Tree: "t2", Root: true},
			{Owner: "o2", Tree: tree, Root: true},
		} {
			if _, err := f.svc.Stop(f.ctx(), r, m.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("stop within %+v: %v", r, err)
			}
		}
		if _, err := f.svc.Stop(f.ctx(), toolReach, "m00000000000000000000000000000000"); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("stop of no monitor: %v", err)
		}
		if f.row(m.ID).Active() != true {
			t.Fatal("a refused stop ended the monitor")
		}
		got, err := f.svc.Stop(f.ctx(), domain.Reach{Owner: owner, Tree: tree, Root: true}, m.ID)
		if err != nil || got.EndReason != domain.EndCancelled {
			t.Fatalf("the panel stops a sub-agent's monitor: %s %v", got.EndReason, err)
		}
	})
}

func TestStopCommittedFirstKeepsTheTickFromDelivering(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		f.to(m.NextAt)
		key := tick(m, m.NextAt)
		out := make(chan workdomain.Outcome, 1)
		in, _ := f.claim()
		go func() { out <- f.attempt(f.ctx(), in) }()
		f.world.waitRead(t, key)
		if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
			t.Fatal(err)
		}
		f.world.finish(t, key, "news\n", 0)
		now := f.clock.Now()
		wantOutcome(t, <-out, workdomain.OutcomeSucceeded, &now)
		if n := f.notices(branch); len(n) != 0 {
			t.Fatalf("a tick after its stop delivered %d notices", len(n))
		}
		if r := f.row(m.ID); r.EndReason != domain.EndCancelled || r.Fires != 0 {
			t.Fatalf("row %s fires %d", r.EndReason, r.Fires)
		}
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		f.noLiveItem(m.ID)
		if f.world.records() != 0 {
			t.Fatal("the stopped tick's process was not let go")
		}
	})
}

func TestDeliveryCommittedFirstThenStops(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		f.fireAt(m.ID)
		got, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
		if err != nil || got.EndReason != domain.EndCancelled || got.Fires != 1 {
			t.Fatalf("stop after a delivery: %+v %v", got, err)
		}
		if n := f.notices(branch); len(n) != 1 {
			t.Fatalf("%d notices, want the one delivered before the stop", len(n))
		}
	})
}

// A close whose release fails, for a reason other than an offline machine
// or a world that is gone, fails its claim and is retried; the row is
// closed only once the release took.
func TestCloseRetriesAFailedRelease(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		f.fireAt(m.ID)
		if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
			t.Fatal(err)
		}
		f.world.releaseHook = func(execenv.StartKey) error { return errTestFailed }
		if out := f.fire(); out.Kind != workdomain.OutcomeFailed || !out.Retryable {
			t.Fatalf("a close whose release failed: %+v", out)
		}
		if f.row(m.ID).Closed {
			t.Fatal("a failed release closed the row")
		}
		f.world.releaseHook = nil
		f.to(f.item(m.ID).Due())
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		if !f.row(m.ID).Closed {
			t.Fatal("the retried close left the row open")
		}
		f.noLiveItem(m.ID)
	})
}

// The release after an ending tick's commit is lost, as a crash loses it:
// the closing claim lets the record go through last_tick_at.
func TestCloseReleasesTheEndingTicksLostRelease(t *testing.T) {
	expiring := every(everyMinute, "check")
	expiring.ExpiresInMS = ptr(everyMinute) // the first beat is the expiry
	for _, c := range []struct {
		name string
		req  domain.Request
		stop bool
		want domain.EndReason
	}{
		{"StopAfterOneTick", every(everyMinute, "check"), true, domain.EndCancelled},
		{"ExpiryTick", expiring, false, domain.EndExpired},
		{"OnceWithACommand", once(start.Add(time.Minute), "check"), false, domain.EndDone},
	} {
		t.Run(c.name, func(t *testing.T) {
			both(t, func(t *testing.T, f *fx) {
				m := f.create(f.in("c1", c.req))
				key := tick(m, m.NextAt)
				f.world.releaseHook = func(k execenv.StartKey) error {
					if k == key {
						return errTestFailed
					}
					return nil
				}
				f.fireAt(m.ID)
				if c.stop {
					if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
						t.Fatal(err)
					}
				}
				f.world.releaseHook = nil
				if r := f.row(m.ID); r.EndReason != c.want || !r.LastTickAt.Equal(m.NextAt) {
					t.Fatalf("ended %q, last tick %v", r.EndReason, r.LastTickAt)
				}
				if !f.world.has(key) {
					t.Fatal("the ending tick's record is gone before the close")
				}
				wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
				if !slices.Contains(f.world.calls(), "release "+string(key)) || f.world.records() != 0 {
					t.Fatalf("the close left %d records, calls %v", f.world.records(), f.world.calls())
				}
				f.noLiveItem(m.ID)
			})
		})
	}
}
