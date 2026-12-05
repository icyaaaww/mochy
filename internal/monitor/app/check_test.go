package app_test

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	envapp "github.com/mochyai/mochy/internal/environment/app"
	"github.com/mochyai/mochy/internal/execenv"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// killedText is the error of a check killed before it exited.
var killedText = domain.Classify(domain.Check{Started: true, TimedOut: true}, "").Error

// waitTimer waits until a timer due at at is armed on the clock.
func (f *fx) waitTimer(at time.Time) {
	f.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		if d, ok := f.clock.NextDeadline(); ok && d.Equal(at) {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("no timer armed for %v", at)
		}
		runtime.Gosched()
	}
}

// fireAsync claims the due item and runs its attempt on ctx in the
// background.
func (f *fx) fireAsync(ctx context.Context) <-chan workdomain.Outcome {
	f.t.Helper()
	in, ok := f.claim()
	if !ok {
		f.t.Fatal("no monitor.fire item is due")
	}
	out := make(chan workdomain.Outcome, 1)
	go func() { out <- f.attempt(ctx, in) }()
	return out
}

// A check past its time is killed and its seal waited for; no output is
// read after the kill.
func TestCheckPastItsTimeIsKilled(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		f.to(m.NextAt)
		key := tick(m, m.NextAt)
		var killed atomic.Bool
		var readsAfter atomic.Int32
		f.world.killHook = func(execenv.StartKey) error { killed.Store(true); return nil }
		f.world.readHook = func(execenv.StartKey, int64) error {
			if killed.Load() {
				readsAfter.Add(1)
			}
			return nil
		}
		out := f.fireAsync(f.ctx())
		f.world.waitRead(t, key)
		f.to(m.NextAt.Add(domain.CheckTimeout))
		next := m.NextAt.Add(2 * time.Minute)
		wantOutcome(t, <-out, workdomain.OutcomeSucceeded, &next)
		r := f.row(m.ID)
		if r.CheckErrors != 1 || r.LastError != killedText || !strings.Contains(r.LastError, "no loop, sleep or --watch") {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if !slices.Contains(f.world.calls(), "kill "+string(key)) || f.world.has(key) {
			t.Fatalf("the check was not killed and let go: %v", f.world.calls())
		}
		if n := readsAfter.Load(); n != 0 {
			t.Fatalf("%d reads after the kill", n)
		}
	})
}

// A check whose world does not answer any read until its time runs out is
// the environment's fault, not a timeout of the command: it is not killed.
func TestCheckUnreachableUntilItsTimeIsTheEnvironments(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		key := tick(m, m.NextAt)
		f.world.readHook = func(execenv.StartKey, int64) error { return errReachless }
		f.to(m.NextAt)
		out := f.fireAsync(f.ctx())
		f.waitTimer(m.NextAt.Add(toolsdomain.WorldRetry))
		f.to(m.NextAt.Add(domain.CheckTimeout))
		<-out
		r := f.row(m.ID)
		if r.CheckErrors != 1 || !strings.Contains(r.LastError, "could not be reached") || r.LastError == killedText {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if slices.Contains(f.world.calls(), "kill "+string(key)) || f.world.has(key) {
			t.Fatalf("an unreachable check was killed, or its record kept: %v", f.world.calls())
		}
	})
}

// A read that succeeds after an unreachable one clears it: the time then
// runs out on the command, which is killed.
func TestCheckReachableAgainThenPastItsTimeIsKilled(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{out: "first\n", hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		key := tick(m, m.NextAt)
		var once sync.Once
		f.world.readHook = func(execenv.StartKey, int64) error {
			err := error(nil)
			once.Do(func() { err = errReachless })
			return err
		}
		f.to(m.NextAt)
		out := f.fireAsync(f.ctx())
		f.waitTimer(m.NextAt.Add(toolsdomain.WorldRetry))
		f.to(m.NextAt.Add(toolsdomain.WorldRetry))
		f.world.waitRead(t, key)
		f.to(m.NextAt.Add(domain.CheckTimeout))
		<-out
		if r := f.row(m.ID); r.CheckErrors != 1 || r.LastError != killedText {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if !slices.Contains(f.world.calls(), "kill "+string(key)) {
			t.Fatalf("calls %v", f.world.calls())
		}
	})
}

// A read the budget cuts short while the world answers its polls clears
// an earlier unreachable read: a command that hangs silently after the
// world is back is killed past its time, not reported unreachable.
func TestCheckThatHangsSilentlyAfterAnUnreachableReadIsKilled(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		key := tick(m, m.NextAt)
		var once sync.Once
		f.world.readHook = func(execenv.StartKey, int64) error {
			err := error(nil)
			once.Do(func() { err = errReachless })
			return err
		}
		f.to(m.NextAt)
		out := f.fireAsync(f.ctx())
		f.waitTimer(m.NextAt.Add(toolsdomain.WorldRetry))
		f.to(m.NextAt.Add(toolsdomain.WorldRetry))
		f.world.waitRead(t, key)
		f.to(m.NextAt.Add(domain.CheckTimeout))
		<-out
		if r := f.row(m.ID); r.CheckErrors != 1 || r.LastError != killedText {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if !slices.Contains(f.world.calls(), "kill "+string(key)) {
			t.Fatalf("calls %v", f.world.calls())
		}
	})
}

// A kill that fails on a check past its time still makes the tick an
// error; one an offline machine kept makes it offline.
func TestCheckPastItsTimeWhoseKillFails(t *testing.T) {
	for name, c := range map[string]struct {
		err     error
		errors  int
		lastErr string
	}{
		"refused": {err: errTestFailed, errors: 1, lastErr: killedText},
		"offline": {err: errOffline},
	} {
		t.Run(name, func(t *testing.T) {
			both(t, func(t *testing.T, f *fx) {
				f.world.script("slow", run{hang: true})
				m := f.create(f.in("c1", every(everyMinute, "slow")))
				key := tick(m, m.NextAt)
				f.world.killHook = func(execenv.StartKey) error { return c.err }
				f.to(m.NextAt)
				out := f.fireAsync(f.ctx())
				f.world.waitRead(t, key)
				f.to(m.NextAt.Add(domain.CheckTimeout))
				<-out
				r := f.row(m.ID)
				if r.CheckErrors != c.errors || r.LastError != c.lastErr || !r.Active() || len(f.notices(branch)) != 0 {
					t.Fatalf("errors %d %q, active %v", r.CheckErrors, r.LastError, r.Active())
				}
			})
		})
	}
}

// A Start that finds no world ends the monitor environment_gone; a read
// that finds no record is an error of the tick.
func TestCheckThatFindsNothing(t *testing.T) {
	notFound := fmt.Errorf("%w: no such world", execenv.ErrNotFound)
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		f.world.readHook = func(execenv.StartKey, int64) error { return notFound }
		f.fireAt(m.ID)
		if r := f.row(m.ID); r.CheckErrors != 1 || !strings.Contains(r.LastError, "could not be read") || !r.Active() {
			t.Fatalf("a read that found nothing: errors %d %q", r.CheckErrors, r.LastError)
		}
		f.world.readHook = nil
		f.world.startHook = func(execenv.StartKey, func() error) error { return notFound }
		f.fireAt(m.ID)
		if r := f.row(m.ID); r.EndReason != domain.EndEnvironmentGone {
			t.Fatalf("a start that found no world ended %q", r.EndReason)
		}
		n := f.notices(branch)
		if len(n) != 1 || monitorNotice(n[0]).Status != inboxdomain.MonitorEnvironmentGone {
			t.Fatalf("%d notices", len(n))
		}
	})
}

func TestCheckKilledEarlierReadsAsKilled(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		key := tick(m, m.NextAt)
		if err := f.world.Start(f.ctx(), key, execenv.Cmd{Script: "slow"}); err != nil {
			t.Fatal(err)
		}
		if err := f.world.Kill(f.ctx(), key, domain.KillGrace); err != nil {
			t.Fatal(err)
		}
		f.fireAt(m.ID)
		if r := f.row(m.ID); r.LastError != killedText || f.world.started(key) != 1 {
			t.Fatalf("a takeover of a killed check: %q, %d runs", r.LastError, f.world.started(key))
		}
	})
}

func TestCheckStartIsRetriedOnceUnderItsKey(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("check", run{out: "news\n"})
		m := f.create(f.in("c1", every(everyMinute, "check")))
		key := tick(m, m.NextAt)
		var mu sync.Mutex
		calls := 0
		f.world.startHook = func(_ execenv.StartKey, start func() error) error {
			mu.Lock()
			calls++
			first := calls == 1
			mu.Unlock()
			if first {
				return errReachless
			}
			return start()
		}
		f.fireAt(m.ID)
		if calls != 2 || f.world.started(key) != 1 || len(f.notices(branch)) != 1 {
			t.Fatalf("%d starts, %d runs, %d notices", calls, f.world.started(key), len(f.notices(branch)))
		}
	})
}

func TestCheckWhoseStartReplyIsLostIsAnErrorAndReleased(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		key := tick(m, m.NextAt)
		f.world.startHook = func(_ execenv.StartKey, start func() error) error {
			if err := start(); err != nil {
				return err
			}
			return errReachless
		}
		f.fireAt(m.ID)
		r := f.row(m.ID)
		if r.CheckErrors != 1 || !strings.Contains(r.LastError, "could not be reached") || !r.LastTickAt.Equal(m.NextAt) {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if f.world.started(key) != 1 || f.world.has(key) {
			t.Fatalf("%d runs; the record the lost reply left is kept", f.world.started(key))
		}
	})
}

func TestCheckOnAnOfflineMachineIsNotAnError(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		f.world.startHook = func(execenv.StartKey, func() error) error { return errOffline }
		next := m.NextAt.Add(time.Minute)
		wantOutcome(t, f.fireAt(m.ID), workdomain.OutcomeSucceeded, &next)
		if r := f.row(m.ID); r.CheckErrors != 0 || !r.LastTickAt.IsZero() || len(f.notices(branch)) != 0 {
			t.Fatalf("row %+v", r)
		}
	})
}

func TestCheckOfflineMidReadKeepsItsRelease(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		key := tick(m, m.NextAt)
		f.world.readHook = func(execenv.StartKey, int64) error { return errOffline }
		var mu sync.Mutex
		var released []execenv.StartKey
		f.world.releaseHook = func(k execenv.StartKey) error {
			mu.Lock()
			defer mu.Unlock()
			released = append(released, k)
			return errDeferred
		}
		f.fireAt(m.ID)
		if r := f.row(m.ID); r.CheckErrors != 0 || !r.LastTickAt.Equal(m.NextAt) || !r.Active() {
			t.Fatalf("row %+v", r)
		}
		if !slices.Equal(released, []execenv.StartKey{key}) {
			t.Fatalf("released %v, want the started tick's record", released)
		}
	})
}

func TestCheckOverItsOutputCapIsKilled(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("loud", run{out: strings.Repeat("x", domain.MaxOutputBytes+10)})
		m := f.create(f.in("c1", every(everyMinute, "loud")))
		key := tick(m, m.NextAt)
		f.fireAt(m.ID)
		if r := f.row(m.ID); !strings.Contains(r.LastError, "more than") || len(f.notices(branch)) != 0 {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
		if !slices.Contains(f.world.calls(), "kill "+string(key)) {
			t.Fatalf("calls %v", f.world.calls())
		}
	})
}

// A kill over the output cap that fails leaves the tick an error.
func TestCheckOverItsOutputCapWhoseKillFails(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("loud", run{out: strings.Repeat("x", domain.MaxOutputBytes+10), hang: true})
		m := f.create(f.in("c1", every(everyMinute, "loud")))
		f.world.killHook = func(execenv.StartKey) error { return errTestFailed }
		f.fireAt(m.ID)
		if r := f.row(m.ID); r.CheckErrors != 1 || !strings.Contains(r.LastError, "more than") || len(f.notices(branch)) != 0 {
			t.Fatalf("errors %d %q", r.CheckErrors, r.LastError)
		}
	})
}

func TestCheckReadRetriesAnUnreachableWorldFromItsOffset(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("check", run{out: "first\n", hang: true})
		m := f.create(f.in("c1", every(everyMinute, "check")))
		key := tick(m, m.NextAt)
		hit := make(chan struct{})
		var once sync.Once
		f.world.readHook = func(_ execenv.StartKey, off int64) error {
			err := error(nil)
			if off > 0 {
				once.Do(func() { close(hit); err = errReachless })
			}
			return err
		}
		f.to(m.NextAt)
		out := f.fireAsync(f.ctx())
		<-hit
		f.waitTimer(m.NextAt.Add(toolsdomain.WorldRetry))
		f.to(m.NextAt.Add(toolsdomain.WorldRetry))
		f.world.waitRead(t, key)
		f.world.finish(t, key, "second\n", 0)
		<-out
		n := f.notices(branch)
		if len(n) != 1 {
			t.Fatalf("%d notices after a read blip", len(n))
		}
		if got := monitorNotice(n[0]).Output; got != "first\nsecond\n" {
			t.Fatalf("output %q, want each byte once", got)
		}
	})
}

func TestCheckYieldLeavesItRunningForTheTakeover(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		f.world.script("slow", run{hang: true})
		m := f.create(f.in("c1", every(everyMinute, "slow")))
		f.to(m.NextAt)
		key := tick(m, m.NextAt)
		in, _ := f.claim()
		yield := make(chan struct{})
		in.Yield = yield
		out := make(chan workdomain.Outcome, 1)
		go func() { out <- f.attempt(f.ctx(), in) }()
		f.world.waitRead(t, key)
		close(yield)
		wantOutcome(t, <-out, workdomain.OutcomeYielded, nil)
		if !f.world.alive(key) || f.row(m.ID).LastTickAt != (time.Time{}) {
			t.Fatal("a yield stopped the check or committed its tick")
		}
		again := f.fireAsync(f.ctx())
		f.world.waitRead(t, key)
		f.world.finish(t, key, "news\n", 0)
		<-again
		if f.world.started(key) != 1 || len(f.notices(branch)) != 1 {
			t.Fatalf("%d runs, %d notices", f.world.started(key), len(f.notices(branch)))
		}
	})
}

func TestCheckRecordIsReleasedAfterItsTickCommits(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		key := tick(m, m.NextAt)
		committed := map[bool]int{}
		f.world.releaseHook = func(k execenv.StartKey) error {
			if k == key {
				committed[f.row(m.ID).LastTickAt.Equal(m.NextAt)]++
			}
			return nil
		}
		f.fireAt(m.ID)
		if committed[false] != 0 || committed[true] != 1 {
			t.Fatalf("releases by commit state %v", committed)
		}
	})
}

func TestCloseWhileOfflineKeepsTheReleases(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		first := m.NextAt
		f.fireAt(m.ID)
		next := f.row(m.ID).NextAt
		if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
			t.Fatal(err)
		}
		f.targets.fail(errOffline)
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		want := []execenv.StartKey{tick(m, next), tick(m, first)}
		if got := f.defers.keys(); !slices.Equal(got, want) {
			t.Fatalf("kept %v, want %v", got, want)
		}
	})
}

// onMachine is the monitors table storing every new monitor as pinned to
// machine.
type onMachine struct {
	app.Repo
	machine kernel.MachineID
}

func (r onMachine) Insert(m domain.Monitor) error {
	m.Machine = r.machine
	return r.Repo.Insert(m)
}

// A machine unmounted from the branch may still run a tick's process: the
// closing claim keeps the releases of both its ticks for the machine's
// connection. A sandbox that is gone holds nothing, and keeps none.
func TestCloseOfAGoneTargetWithATickInFlight(t *testing.T) {
	for _, machine := range []kernel.MachineID{"mac1", ""} {
		t.Run("machine "+string(machine), func(t *testing.T) {
			t.Parallel()
			matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
				f := newFxWith(t, db, func(d app.Deps) app.Deps {
					bind := d.Bind
					d.Bind = func(tx store.Tx) app.Repo { return onMachine{bind(tx), machine} }
					return d
				})
				m := f.create(f.in("c1", every(everyMinute, "slow")))
				first := m.NextAt
				f.fireAt(m.ID)
				f.world.script("slow", run{hang: true})
				next := f.row(m.ID).NextAt
				f.to(next)
				in, _ := f.claim()
				yield := make(chan struct{})
				in.Yield = yield
				out := make(chan workdomain.Outcome, 1)
				go func() { out <- f.attempt(f.ctx(), in) }()
				f.world.waitRead(t, tick(m, next))
				close(yield)
				wantOutcome(t, <-out, workdomain.OutcomeYielded, nil)
				if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
					t.Fatal(err)
				}
				f.targets.fail(envapp.ErrTargetGone)
				wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
				var want []execenv.StartKey
				if machine != "" {
					want = []execenv.StartKey{tick(m, next), tick(m, first)}
				}
				if got := f.defers.keys(); !slices.Equal(got, want) {
					t.Fatalf("kept %v, want %v", got, want)
				}
			})
		})
	}
}
