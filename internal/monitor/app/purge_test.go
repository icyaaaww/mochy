package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	monitordata "github.com/mochyai/mochy/internal/monitor/data"
	"github.com/mochyai/mochy/internal/monitor/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

// listed reports whether the conversation's list shows the monitor id.
func (f *fx) listed(id domain.ID) bool {
	f.t.Helper()
	ms, err := f.svc.List(f.ctx(), toolReach)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, m := range ms {
		if m.ID == id {
			return true
		}
	}
	return false
}

// purged reports whether the monitor id has no row any more.
func (f *fx) purged(id domain.ID) bool {
	f.t.Helper()
	err := f.db.Read(f.ctx(), func(_ context.Context, h store.Snapshot) error {
		_, err := monitordata.ReadBind(h).Get(id)
		return err
	})
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		f.t.Fatal(err)
	}
	return errors.Is(err, store.ErrNotFound)
}

func (f *fx) purge() {
	f.t.Helper()
	if err := f.svc.Purge(f.ctx()); err != nil {
		f.t.Fatal(err)
	}
}

// An ended monitor stays as long as the list shows it, a day, and is
// deleted after: its prompt and command go with it, the list no longer
// has it, and a stop of it finds no monitor. An active monitor stays
// whatever its age.
func TestPurgeDeletesAMonitorADayAfterItEnded(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		active := f.create(f.in("c1", every(everyTenMin, "")))
		stopped := f.create(f.in("c2", every(everyTenMin, "check")))
		f.to(start.Add(time.Minute))
		if _, err := f.svc.Stop(f.ctx(), toolReach, stopped.ID); err != nil {
			t.Fatal(err)
		}
		endedAt := f.row(stopped.ID).EndedAt

		f.to(endedAt.Add(domain.ListEndedWithin))
		f.purge()
		if f.purged(stopped.ID) || !f.listed(stopped.ID) {
			t.Fatal("a monitor ended a day ago to the millisecond was purged or unlisted")
		}

		f.to(endedAt.Add(domain.ListEndedWithin + time.Millisecond))
		f.purge()
		if !f.purged(stopped.ID) || f.listed(stopped.ID) {
			t.Fatal("a monitor ended over a day ago was kept")
		}
		if _, err := f.svc.Stop(f.ctx(), toolReach, stopped.ID); !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("stop of a purged monitor: %v, want not found", err)
		}
		f.to(start.Add(30 * 24 * time.Hour))
		f.purge()
		if f.purged(active.ID) || !f.row(active.ID).Active() {
			t.Fatal("the purge took an active monitor")
		}
	})
}

// A backlog larger than one Tx's batch is worked through in one Purge.
func TestPurgeWorksThroughABacklog(t *testing.T) {
	var meter storetest.Meter
	both(t, func(t *testing.T, f *fx) {
		const n = 501
		cut := start.Add(time.Millisecond)
		// Seed the backlog already ended to avoid an UPDATE and a full
		// read per row. End the extra monitor exactly at the cutoff.
		req := every(everyTenMin, "true")
		monitors := make([]domain.Monitor, n+1)
		for i := range monitors {
			o := domain.Origin{Owner: owner, Branch: branch, Tree: tree, RootBranch: branch, RootTree: tree,
				Exec: kernel.ExecID(fmt.Sprintf("bulk-%d", i))}
			m, err := domain.Admit(req, o, start)
			if err != nil {
				t.Fatal(err)
			}
			if i < n {
				m.EndReason, m.EndedAt = domain.EndExpired, start
			}
			monitors[i] = m
		}
		atCut := monitors[n].ID
		err := f.db.InTx(f.ctx(), func(_ context.Context, tx store.Tx) error {
			r := monitordata.Bind(tx)
			for _, m := range monitors {
				if err := r.Insert(m); err != nil {
					return err
				}
				if m.ID == atCut {
					if _, _, err := r.End(atCut, domain.EndExpired, cut); err != nil {
						return err
					}
				}
				if err := r.MarkClosed(m.ID); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		f.to(cut.Add(domain.ListEndedWithin))
		before := meter.Counts()
		if err := f.svc.Purge(meter.Watch(f.ctx())); err != nil {
			t.Fatal(err)
		}
		if got := meter.Counts().Sub(before).Txs; got < 2 {
			t.Fatalf("purged %d rows in %d transactions, want more than one batch", n, got)
		}
		err = f.db.Read(f.ctx(), func(_ context.Context, h store.Snapshot) error {
			r := monitordata.ReadBind(h)
			for _, m := range monitors[:n] {
				if _, err := r.Get(m.ID); !errors.Is(err, store.ErrNotFound) {
					return fmt.Errorf("after purge Get(%s) = %v, want not found", m.ID, err)
				}
			}
			kept, err := r.Get(atCut)
			if err != nil {
				return fmt.Errorf("monitor at cutoff: %w", err)
			}
			if !kept.Closed || !kept.EndedAt.Equal(cut) {
				return fmt.Errorf("monitor at cutoff: closed=%v ended=%v", kept.Closed, kept.EndedAt)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}, matrix.Wrap(meter.Wrap))
}

// A monitor whose close has not run yet stays however long ago it ended:
// a process down for over a day comes back to a due close and a due
// purge, and the purge must leave the row the close reads. The close then
// releases the stopped tick and closes the row, which goes a purge later.
func TestPurgeWaitsForTheCloseOfAMonitorStoppedMidTick(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyMinute, "check")))
		first := m.NextAt
		f.fireAt(m.ID)
		next := f.row(m.ID).NextAt
		f.to(first.Add(10 * time.Second))
		if _, err := f.svc.Stop(f.ctx(), toolReach, m.ID); err != nil {
			t.Fatal(err)
		}
		f.to(f.clock.Now().Add(25 * time.Hour))
		f.purge()
		if f.purged(m.ID) {
			t.Fatal("the purge took a stopped monitor before its close")
		}
		wantOutcome(t, f.fire(), workdomain.OutcomeSucceeded, nil)
		f.noLiveItem(m.ID)
		if !slices.Contains(f.world.calls(), "release "+string(tick(m, next))) {
			t.Fatalf("the close did not release the stopped tick: %v", f.world.calls())
		}
		f.purge()
		if !f.purged(m.ID) {
			t.Fatal("a closed monitor ended over a day ago was kept")
		}
	})
}

// A monitor whose item went Dead is ended failed and closed in the Dead
// Tx, so a purge a day later takes it.
func TestPurgeTakesAMonitorWhoseItemWentDead(t *testing.T) {
	both(t, func(t *testing.T, f *fx) {
		m := f.create(f.in("c1", every(everyTenMin, "")))
		err := f.db.InTx(f.ctx(), func(ctx context.Context, tx store.Tx) error {
			return f.svc.Terminated(ctx, tx, m.ID, true)
		})
		if err != nil {
			t.Fatal(err)
		}
		r := f.row(m.ID)
		if r.EndReason != domain.EndFailed {
			t.Fatalf("a dead item left its monitor %q", r.EndReason)
		}
		f.to(r.EndedAt.Add(domain.ListEndedWithin + time.Millisecond))
		f.purge()
		if !f.purged(m.ID) {
			t.Fatal("a dead monitor ended over a day ago was kept")
		}
	})
}
