package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	machinedomain "github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

var errInjected = errors.New("injected")

// wantRetry checks that out failed in a way that spends a retry.
func wantRetry(t *testing.T, out workdomain.Outcome) {
	t.Helper()
	if out.Kind != workdomain.OutcomeFailed || !out.Retryable {
		t.Fatalf("outcome %+v, want a retryable failure", out)
	}
}

// stoppedStream is a stream that followed its command until a stop, and
// its key; its attempt has ended for the claims that close it.
func (f *fx) stoppedStream() (domain.Monitor, execenv.StartKey) {
	f.t.Helper()
	f.world.script("follow", run{hang: true})
	m := f.create(f.in("c1", streamOf("follow")))
	a := f.follow()
	f.following(a)
	stopped, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	f.to(a.at.Add(domain.StreamRecheck))
	a.end(f.t)
	return stopped, domain.StreamKey(m.ID)
}

// A stop of an ended stream's process that fails, for a reason other than
// an offline machine or a world that is gone, fails its claim and is
// retried; the day's wait starts only once the kill took. The close a day
// on marks the row closed only after the release and the fence both took.
func TestStreamClosesOnlyOnceItsStopsTookEffect(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m, key := f.stoppedStream()
		f.world.killHook = func(execenv.StartKey) error { return errInjected }
		wantRetry(t, f.fire())
		if !f.world.alive(key) {
			t.Fatal("the failed kill stopped the process")
		}
		f.world.killHook = nil
		f.to(f.item(m.ID).Due())
		release := m.ReleaseAt()
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, &release)
		if f.world.alive(key) {
			t.Fatal("the retried kill left the process running")
		}
		f.to(release)
		f.world.releaseHook = func(execenv.StartKey) error { return errInjected }
		wantRetry(t, f.fire())
		if f.row(m.ID).Closed || !f.world.has(key) {
			t.Fatal("a failed release closed the row")
		}
		f.world.releaseHook = nil
		f.to(f.item(m.ID).Due())
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		if !f.row(m.ID).Closed {
			t.Fatal("the close did not close the row")
		}
		calls := f.world.calls()
		if i := slices.Index(calls, "release "+string(key)); i < 0 || !slices.Contains(calls[i:], "kill "+string(key)) {
			t.Fatalf("the close did not release then fence the key: %v", calls)
		}
	})
}

// A panic in the world's read code fails the attempt, retried like any
// failed read; the process keeps running.
func TestStreamReadPanicFailsTheAttempt(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{hang: true})
		m := f.create(f.in("c1", streamOf("follow")))
		f.world.readHook = func(execenv.StartKey, int64) error { panic("boom") }
		wantRetry(t, f.fire())
		if r := f.row(m.ID); !r.Active() || !f.world.alive(domain.StreamKey(m.ID)) {
			t.Fatalf("row %+v", r)
		}
	})
}

// A world that goes while its stream is followed ends the stream
// environment_gone with its notice: found at the minute's recheck when the
// stream is quiet, or when its record is gone with it.
func TestStreamEndsWhenItsWorldGoesWhileFollowed(t *testing.T) {
	for name, quiet := range map[string]bool{"at the recheck": true, "with its record": false} {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, f *fx) {
				f.world.script("follow", run{hang: true})
				m := f.create(f.in("c1", streamOf("follow")))
				a := f.follow()
				f.following(a)
				f.targets.fail(envapp.ErrTargetGone)
				if quiet {
					f.to(a.at.Add(domain.StreamRecheck))
				} else if err := f.world.Release(f.ctx(), domain.StreamKey(m.ID)); err != nil {
					t.Fatal(err)
				}
				wantOutcome(t, a.end(t), workdomain.OutcomeSucceeded, ptr(f.clock.Now()))
				n := f.notices(branch)
				if r := f.row(m.ID); r.EndReason != domain.EndEnvironmentGone || len(n) != 1 ||
					monitorNotice(n[0]).Status != inboxdomain.MonitorEnvironmentGone {
					t.Fatalf("ended %q with %d notices", r.EndReason, len(n))
				}
			})
		})
	}
}

// burst is n lines "l000"... at once.
func burst(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "l%03d\n", i)
	}
	return b.String()
}

// An expiry that comes while the exit's lines wait for the bucket ends
// the stream quietly, as it would have a moment before: no exit notice.
func TestStreamExpiresWhileItsLastLinesWait(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{hang: true})
		req := streamOf("follow")
		req.ExpiresInMS = ptr(int64(90 * time.Second / time.Millisecond))
		m := f.create(f.in("c1", req))
		key := domain.StreamKey(m.ID)
		a := f.follow()
		f.following(a)
		f.to(start.Add(domain.StreamRecheck))
		f.waitTimer(start.Add(90 * time.Second))
		at := start.Add(89500 * time.Millisecond)
		f.to(at)
		f.world.emitRead(t, key, burst(domain.BucketLines))
		f.waitTimer(at.Add(domain.StreamPoll))
		f.to(at.Add(domain.StreamPoll))
		f.waitTimer(start.Add(90 * time.Second))
		f.world.finish(t, key, "last\n", 0)
		wait := at.Add(domain.StreamPoll + time.Minute/domain.BucketRefill)
		f.waitTimer(wait)
		f.to(wait)
		wantOutcome(t, a.end(t), workdomain.OutcomeSucceeded, &wait)
		if r := f.row(m.ID); r.EndReason != domain.EndExpired {
			t.Fatalf("ended %q", r.EndReason)
		}
		if n := f.notices(branch); len(n) != 1 || monitorNotice(n[0]).Status != inboxdomain.MonitorFired {
			t.Fatalf("%d notices, the last %+v", len(n), monitorNotice(n[len(n)-1]))
		}
	})
}

// A burst past the bucket goes as its newest 200 lines; lines after it
// wait for the bucket to refill one, in a delivery and at the exit alike.
func TestStreamWaitsForTheBucket(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{out: burst(250), hang: true})
		m := f.create(f.in("c1", streamOf("follow")))
		key := domain.StreamKey(m.ID)
		a := f.follow()
		t0 := start.Add(domain.StreamPoll)
		f.waitTimer(t0)
		f.to(t0)
		f.following(a)
		n := f.notices(branch)
		if len(n) != 1 || monitorNotice(n[0]).Stream.Lines != domain.BucketLines || monitorNotice(n[0]).Stream.Held.Lines != 50 {
			t.Fatalf("the burst: %d notices", len(n))
		}
		line := time.Minute / domain.BucketRefill
		f.take(branch)
		f.world.emitRead(t, key, "more\n")
		f.waitTimer(t0.Add(domain.StreamPoll))
		f.to(t0.Add(domain.StreamPoll))
		f.waitTimer(t0.Add(line))
		if n := f.outputs(branch); len(n) != 0 {
			t.Fatalf("a line went before the bucket had one: %q", n)
		}
		f.to(t0.Add(line))
		f.following(a)
		if got := f.outputs(branch); !slices.Equal(got, []string{noticeKey(m, 1255) + "=more"}) {
			t.Fatalf("after the refill: %q", got)
		}
		f.take(branch)
		f.world.finish(t, key, "bye\n", 0)
		f.waitTimer(t0.Add(2 * line))
		if n := f.outputs(branch); len(n) != 0 {
			t.Fatalf("the exit went before the bucket had a line: %q", n)
		}
		f.to(t0.Add(2 * line))
		wantOutcome(t, a.end(t), workdomain.OutcomeSucceeded, ptr(t0.Add(2*line)))
		if got := f.outputs(branch); !slices.Equal(got, []string{endKey(m) + "=bye"}) {
			t.Fatalf("the exit: %q", got)
		}
	})
}

// A stream told to stop after its first lines ends done with them, and
// is closed in the same two claims as any other.
func TestStreamNotRecurringEndsWithItsFirstLines(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{out: "first\nsecond\n", hang: true})
		req := streamOf("follow")
		req.Recurring = ptr(false)
		m := f.create(f.in("c1", req))
		key := domain.StreamKey(m.ID)
		a := f.follow()
		f.waitTimer(start.Add(domain.StreamPoll))
		f.to(start.Add(domain.StreamPoll))
		wantOutcome(t, a.end(t), workdomain.OutcomeSucceeded, ptr(start.Add(domain.StreamPoll)))
		r := f.row(m.ID)
		if got := f.outputs(branch); r.EndReason != domain.EndDone || !slices.Equal(got, []string{endKey(m) + "=first\nsecond"}) {
			t.Fatalf("ended %q with %q", r.EndReason, got)
		}
		release := r.ReleaseAt()
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, &release)
		if f.world.alive(key) || !f.world.has(key) {
			t.Fatal("the first close did not stop the process, or let its output go")
		}
		f.to(release)
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		f.noLiveItem(m.ID)
		if !f.row(m.ID).Closed {
			t.Fatal("the second close left the row open")
		}
	})
}

// The exit's notice says a failing code, or that the process was lost.
func TestStreamExitNotices(t *testing.T) {
	for name, lost := range map[string]bool{"failed": false, "lost": true} {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, f *fx) {
				f.world.script("follow", run{hang: true})
				m := f.create(f.in("c1", streamOf("follow")))
				key := domain.StreamKey(m.ID)
				a := f.follow()
				f.following(a)
				if lost {
					f.world.lose(t, key)
				} else {
					f.world.finish(t, key, "", 3)
				}
				wantOutcome(t, a.end(t), workdomain.OutcomeSucceeded, ptr(f.clock.Now()))
				n := f.notices(branch)
				if len(n) != 1 {
					t.Fatalf("%d notices", len(n))
				}
				got := monitorNotice(n[0])
				if got.Status != inboxdomain.MonitorExited || (got.Exit == nil) != lost || !lost && *got.Exit != 3 {
					t.Fatalf("the exit's notice %+v", got)
				}
				if r := f.row(m.ID); r.EndReason != domain.EndExited {
					t.Fatalf("ended %q", r.EndReason)
				}
			})
		})
	}
}

// A machine that goes offline while its stream is read ends the attempt
// for a later one at no cost of a retry; the stream runs on.
func TestStreamMachineOfflineWhileRead(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{hang: true})
		m := f.create(f.in("c1", streamOf("follow")))
		f.world.readHook = func(execenv.StartKey, int64) error { return errOffline }
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, ptr(start.Add(machinedomain.OfflineRetry)))
		if r := f.row(m.ID); !r.Active() || !f.world.alive(domain.StreamKey(m.ID)) {
			t.Fatalf("row %+v", r)
		}
	})
}

// Each takeover of a stream spends one of its item's retries, and each
// delivery after it gives it back: a stream taken over more times than
// its budget, with deliveries in between, never goes Dead.
func TestStreamTakeoversBetweenDeliveriesDoNotAddUp(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("follow", run{hang: true})
		m := f.create(f.in("c1", streamOf("follow")))
		key := domain.StreamKey(m.ID)
		if err := f.world.Start(f.ctx(), key, execenv.Cmd{Script: "follow"}); err != nil {
			t.Fatal(err)
		}
		reg, _ := f.reg.Lookup(domain.KindStream)
		in, _ := f.claim()
		for k := range 25 {
			at := f.clock.Now()
			ctx, cancel := context.WithCancel(f.ctx())
			done := make(chan workdomain.Outcome, 1)
			go func() { done <- reg.Handler.Handle(ctx, in) }()
			f.world.emitRead(t, key, fmt.Sprintf("n%d\n", k))
			f.waitTimer(at.Add(domain.StreamPoll))
			f.to(at.Add(domain.StreamPoll))
			f.waitTimer(at.Add(domain.StreamRecheck))
			// The holder dies: its attempt ends without a word, and its
			// lease goes for the next to take the item over.
			cancel()
			<-done
			if n := f.outputs(branch); len(n) != 1 {
				t.Fatalf("takeover %d: %q", k, n)
			}
			f.take(branch)
			err := f.db.InTx(f.ctx(), func(_ context.Context, tx store.Tx) error { return f.db.Leases().Release(tx, in.Lease) })
			if err != nil {
				t.Fatal(err)
			}
			in = f.takeOver()
		}
		if it := f.item(m.ID); it.State() != workdomain.Running || it.Snapshot().Failures != 1 {
			t.Fatalf("item %v with %d failures", it.State(), it.Snapshot().Failures)
		}
	})
}
