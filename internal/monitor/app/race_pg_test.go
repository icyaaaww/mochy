package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/monitor/app"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// gate holds the first call of one Repo method after it is armed, once
// the call has run inside its Tx and so holds what it locked, until the
// test opens it.
type gate struct {
	op    string
	at    chan struct{}
	open  chan struct{}
	mu    sync.Mutex
	armed bool
}

func newGate(op string) *gate {
	return &gate{op: op, at: make(chan struct{}), open: make(chan struct{})}
}

func (g *gate) arm() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.armed = true
}

func (g *gate) hold(op string) {
	g.mu.Lock()
	first := g.armed && op == g.op
	if first {
		g.armed = false
		close(g.at)
	}
	g.mu.Unlock()
	if first {
		<-g.open
	}
}

// gated is the monitors table with g's method held.
type gated struct {
	app.Repo
	g *gate
}

func (r gated) Advance(m, from domain.Monitor) (bool, error) {
	ok, err := r.Repo.Advance(m, from)
	r.g.hold("advance")
	return ok, err
}

func (r gated) Stop(id domain.ID, reach domain.Reach, now time.Time) (domain.Monitor, bool, error) {
	m, ok, err := r.Repo.Stop(id, reach, now)
	r.g.hold("stop")
	return m, ok, err
}

func (r gated) CountActive(owner kernel.OwnerID, rootTree kernel.TreeID) (int, error) {
	n, err := r.Repo.CountActive(owner, rootTree)
	r.g.hold("count")
	return n, err
}

// pgRace runs fn on PG only, with g holding the service's Repo and lw
// watching lock waits.
func pgRace(t *testing.T, g *gate, lw *storetest.LockWaits, fn func(t *testing.T, f *fx)) {
	t.Parallel()
	matrix.Run(t, migrations, func(t *testing.T, db store.DB) {
		if db.Engine() != store.EnginePG {
			t.Skip("needs concurrent transactions")
		}
		f := newFxWith(t, db, func(d app.Deps) app.Deps {
			bind := d.Bind
			d.Bind = func(tx store.Tx) app.Repo { return gated{bind(tx), g} }
			return d
		})
		t.Cleanup(func() {
			select {
			case <-g.open:
			default:
				close(g.open)
			}
		})
		fn(t, f)
	}, matrix.Wrap(lw.Wrap))
}

func TestStopCommittedFirstDeliversNothingPG(t *testing.T) {
	g, lw := newGate("stop"), &storetest.LockWaits{}
	pgRace(t, g, lw, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		f.to(m.NextAt)
		g.arm()
		stopped := make(chan error, 1)
		go func() {
			_, err := f.svc.Stop(f.ctx(), toolReach, m.ID)
			stopped <- err
		}()
		<-g.at
		out := f.fireAsync(lw.Watch(f.ctx()))
		lw.Await(t, 1)
		close(g.open)
		if err := <-stopped; err != nil {
			t.Fatal(err)
		}
		now := f.clock.Now()
		wantOutcome(t, <-out, workdomain.OutcomeSucceeded, &now)
		if r := f.row(m.ID); r.EndReason != domain.EndCancelled || r.Fires != 0 || len(f.notices(branch)) != 0 {
			t.Fatalf("a tick behind a stop: %s, %d fires, %d notices", r.EndReason, r.Fires, len(f.notices(branch)))
		}
		f.drain()
		f.noLiveItem(m.ID)
	})
}

func TestDeliveryCommittedFirstThenStopsPG(t *testing.T) {
	g, lw := newGate("advance"), &storetest.LockWaits{}
	pgRace(t, g, lw, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		f.to(m.NextAt)
		g.arm()
		out := f.fireAsync(f.ctx())
		<-g.at
		stopped := make(chan domain.Monitor, 1)
		go func() {
			got, err := f.svc.Stop(lw.Watch(f.ctx()), toolReach, m.ID)
			if err != nil {
				t.Error(err)
			}
			stopped <- got
		}()
		lw.Await(t, 1)
		close(g.open)
		next := m.NextAt.Add(10 * time.Minute)
		wantOutcome(t, <-out, workdomain.OutcomeSucceeded, &next)
		if got := <-stopped; got.EndReason != domain.EndCancelled || got.Fires != 1 {
			t.Fatalf("the stop after a delivery: %s, %d fires", got.EndReason, got.Fires)
		}
		if n := f.notices(branch); len(n) != 1 {
			t.Fatalf("%d notices, want the delivered one", len(n))
		}
		f.drain()
		f.noLiveItem(m.ID)
	})
}

func TestParentAndSubAgentRaceForTheLastSlotPG(t *testing.T) {
	g, lw := newGate("count"), &storetest.LockWaits{}
	pgRace(t, g, lw, func(t *testing.T, f *fx) {
		f.subAgent("t2", "b2")
		for i := 1; i < domain.MaxActivePerConversation; i++ {
			f.create(f.in(fmt.Sprintf("c%d", i), every(everyTenMin, "")))
		}
		g.arm()
		parent := make(chan error, 1)
		go func() {
			_, err := f.svc.Create(f.ctx(), f.in("last", every(everyTenMin, "")))
			parent <- err
		}()
		<-g.at
		sub := make(chan error, 1)
		go func() {
			in := f.in("s1", every(everyTenMin, ""))
			in.Branch, in.Tree = "b2", "t2"
			_, err := f.svc.Create(lw.Watch(f.ctx()), in)
			sub <- err
		}()
		lw.Await(t, 1)
		close(g.open)
		if err := <-parent; err != nil {
			t.Fatalf("the creator holding the conversation: %v", err)
		}
		if err := <-sub; !errors.Is(err, domain.ErrRejected) {
			t.Fatalf("the sub-agent behind it: %v, want the limit", err)
		}
		ms, err := f.svc.List(f.ctx(), domain.Reach{Owner: owner, Tree: tree, Root: true})
		if err != nil || len(ms) != domain.MaxActivePerConversation {
			t.Fatalf("%d active monitors: %v", len(ms), err)
		}
	})
}

func TestConcurrentReplaysOfOneCallCreateOncePG(t *testing.T) {
	g, lw := newGate("count"), &storetest.LockWaits{}
	pgRace(t, g, lw, func(t *testing.T, f *fx) {
		g.arm()
		first := make(chan domain.Monitor, 1)
		go func() {
			m, err := f.svc.Create(f.ctx(), f.in("c1", every(everyTenMin, "")))
			if err != nil {
				t.Error(err)
			}
			first <- m
		}()
		<-g.at
		again := make(chan domain.Monitor, 1)
		go func() {
			m, err := f.svc.Create(lw.Watch(f.ctx()), f.in("c1", every(everyTenMin, "")))
			if err != nil {
				t.Error(err)
			}
			again <- m
		}()
		lw.Await(t, 1)
		close(g.open)
		a, b := <-first, <-again
		if a.ID == "" || a.ID != b.ID {
			t.Fatalf("replays created %s and %s", a.ID, b.ID)
		}
		ms, err := f.svc.List(f.ctx(), toolReach)
		if err != nil || len(ms) != 1 {
			t.Fatalf("%d monitors: %v", len(ms), err)
		}
	})
}

// fireSpecAttempts is monitor.fire's MaxAttempts: the attempt after that
// many failures is the one whose failure makes the item Dead.
const fireSpecAttempts = 20

func TestStopRacingDeadConvergesPG(t *testing.T) {
	g, lw := newGate("stop"), &storetest.LockWaits{}
	pgRace(t, g, lw, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		f.notify.set(func(context.Context) error { return errTestFailed })
		f.to(m.NextAt)
		// The attempt before the last one MaxAttempts allows.
		for range fireSpecAttempts {
			f.to(f.item(m.ID).Due())
			f.fire()
		}
		f.to(f.item(m.ID).Due())
		in, ok := f.claim()
		if !ok || in.No != fireSpecAttempts+1 {
			t.Fatalf("last claim: ok=%v, attempt %d", ok, in.No)
		}
		reg, _ := f.reg.Lookup(domain.KindFire)
		out := reg.Handler.Handle(f.ctx(), in)
		g.arm()
		var stopped domain.Monitor
		stopErr := make(chan error, 1)
		go func() {
			var err error
			stopped, err = f.svc.Stop(f.ctx(), toolReach, m.ID)
			stopErr <- err
		}()
		<-g.at
		spec, _ := f.reg.Spec(domain.KindFire)
		ended := make(chan error, 1)
		go func() {
			_, err := f.work.End(lw.Watch(f.ctx()), in.No, in.Lease, out, f.clock.Now(), spec)
			ended <- err
		}()
		lw.Await(t, 1)
		close(g.open)
		if err := <-stopErr; err != nil {
			t.Fatalf("stop: %v", err)
		}
		if err := <-ended; err != nil && !errors.Is(err, workdomain.ErrStaleAttempt) {
			t.Fatalf("the attempt's end: %v", err)
		}
		r := f.row(m.ID)
		if r.EndReason != domain.EndCancelled && r.EndReason != domain.EndFailed {
			t.Fatalf("ended %q", r.EndReason)
		}
		notices := len(f.notices(branch))
		if stopped.EndReason != r.EndReason || !r.Closed || r.Fires != 0 || notices != 0 {
			t.Fatalf("stop returned %q, stored %q, closed=%v, fires=%d, notices=%d",
				stopped.EndReason, r.EndReason, r.Closed, r.Fires, notices)
		}
		// A transaction redo must not repeat the attempt or lose its end.
		it, records, err := f.work.Get(f.ctx(), workapp.RefID(in.ItemID))
		if err != nil {
			t.Fatal(err)
		}
		if it.State() != workdomain.Dead || len(records) != fireSpecAttempts+1 {
			t.Fatalf("item %v with %d records, want Dead after %d attempts", it.State(), len(records), fireSpecAttempts+1)
		}
		for _, rec := range records {
			if rec.Outcome.Kind != workdomain.OutcomeFailed || !rec.Outcome.Retryable {
				t.Fatalf("attempt %d: %+v, want retryable failure", rec.No, rec.Outcome)
			}
		}
		f.drain()
		f.noLiveItem(m.ID)
	})
}
