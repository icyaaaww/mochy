// Package machinetest is the repository contract shared by SQL and app fakes.
package machinetest

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

func holding(t *testing.T, st Subject, id string, dead bool) (*domain.Machine, kernel.LeaseRef) {
	t.Helper()
	m := PairedMachine(id, "owner-1", domain.Fingerprint("fp-"+id))
	_, done := st.Holds.Hold(context.Background(), domain.LeaseKey(m.ID()))
	t.Cleanup(done)
	var ref kernel.LeaseRef
	must(t, "hold", do(t, st, func(tx app.Tx) error {
		if err := tx.CreateMachine(m); err != nil {
			return err
		}
		var err error
		ref, err = tx.AcquireLease(domain.LeaseKey(m.ID()))
		return err
	}))
	if dead {
		must(t, "expire holder", st.Expire(ref))
	}
	return m, ref
}

func newCall(t *testing.T, m *domain.Machine, id string, op domain.Op, caller kernel.LeaseRef, deadline time.Time) *domain.Call {
	t.Helper()
	route := domain.Route{Kind: domain.RouteRemote, Epoch: 1}
	c, _, err := domain.NewCall(domain.CallID(id), m, route, op, caller, domain.SealedHeaders("sealed"), deadline)
	must(t, "new call", err)
	return c
}

func testCallsAndBody(t *testing.T, st Subject) {
	ctx := context.Background()
	m, ref := holding(t, st, "m-calls", false)
	c := newCall(t, m, "c-1", domain.Op{Kind: "fs.stat", Payload: []byte(`{"p":1}`)}, kernel.LeaseRef{}, now.Add(time.Minute))
	relay := newCall(t, m, "c-relay", domain.Op{Kind: "httprelay.request"}, kernel.LeaseRef{Key: "egress:r1", Gen: 3}, now.Add(time.Minute))
	must(t, "create", do(t, st, func(tx app.Tx) error { return errors.Join(tx.CreateCall(c), tx.CreateCall(relay)) }))
	wantErr(t, "create twice", do(t, st, func(tx app.Tx) error { return tx.CreateCall(c) }), app.ErrConflict)
	for _, want := range []*domain.Call{c, relay} {
		got, ver, err := st.GetCall(ctx, want.ID())
		must(t, "get", err)
		if !reflect.DeepEqual(got.Snapshot(), want.Snapshot()) || ver != 1 {
			t.Fatalf("get = %+v v%d,\nwant %+v v1", got.Snapshot(), ver, want.Snapshot())
		}
	}
	hv := domain.HolderView{Machine: m.ID(), State: domain.StateConnected, Epoch: domain.Epoch(ref.Gen)}
	if _, _, _, err := c.Dispatch(hv, now); err != nil {
		t.Fatal(err)
	}
	end := domain.Completed()
	chunks, err := domain.AppendChunks(c, 0, []domain.BodyChunk{{Seq: 1, Data: []byte("a")}, {Seq: 2, Data: []byte("b"), End: &end}})
	must(t, "domain append", err)
	if _, err := c.Report(m.ID(), domain.Epoch(ref.Gen), end, now); err != nil {
		t.Fatal(err)
	}
	must(t, "append and save", do(t, st, func(tx app.Tx) error {
		return errors.Join(tx.AppendChunks(c.ID(), 0, ref, chunks), tx.SaveCall(c, 1))
	}))
	for _, tc := range []struct {
		name  string
		seq   kernel.Seq
		lease kernel.LeaseRef
		want  error
	}{
		{"stale expected seq", 0, ref, app.ErrConflict},
		{"wrong lease", 2, kernel.LeaseRef{Key: ref.Key, Gen: ref.Gen + 7}, app.ErrLeaseLost},
	} {
		err := do(t, st, func(tx app.Tx) error {
			return tx.AppendChunks(c.ID(), tc.seq, tc.lease, []domain.BodyChunk{{Seq: tc.seq + 1, Data: []byte("x")}})
		})
		wantErr(t, "append "+tc.name, err, tc.want)
	}
	first, err := st.ReadBody(ctx, c.ID(), 0, 1)
	must(t, "read first", err)
	rest, err := st.ReadBody(ctx, c.ID(), 1, 10)
	must(t, "read rest", err)
	if got := append(first, rest...); !reflect.DeepEqual(got, chunks) {
		t.Fatalf("body = %+v, want %+v", got, chunks)
	}
	if none, err := st.ReadBody(ctx, relay.ID(), 0, 10); err != nil || len(none) != 0 {
		t.Fatalf("empty body = %+v, %v", none, err)
	}
	open, err := st.ListCalls(ctx, app.CallFilter{Machine: m.ID()})
	must(t, "list open", err)
	ended, err := st.ListCalls(ctx, app.CallFilter{Machine: m.ID(), States: []domain.CallState{domain.CallEndedState}})
	must(t, "list ended", err)
	if len(open) != 1 || open[0].ID() != relay.ID() || len(ended) != 1 || ended[0].Outcome() != end {
		t.Fatalf("open %d ended %d", len(open), len(ended))
	}
}

// testListDue: a machine is due when its key is not connected at a gen
// past its recorded end (here its holder died) or when it has open calls
// that are not deferred orders waiting in the queue; a live holder with
// none, a recorded end and a revoked machine are not.
func testListDue(t *testing.T, st Subject) {
	ctx := context.Background()
	m, _ := holding(t, st, "m-due-lapsed", true)
	late := newCall(t, m, "c-late", domain.Op{Kind: "fs.stat"}, kernel.LeaseRef{}, now.Add(-time.Second))
	must(t, "create late call", do(t, st, func(tx app.Tx) error { return tx.CreateCall(late) }))
	ended, eref := holding(t, st, "m-due-ended", false)
	must(t, "let go", do(t, st, func(tx app.Tx) error {
		return errors.Join(tx.ReleaseLease(eref), tx.EndHolding(ended.ID(), domain.HoldingEnd{Epoch: domain.Epoch(eref.Gen), At: now}))
	}))
	unended, uref := holding(t, st, "m-due-unended", false)
	must(t, "let go unrecorded", do(t, st, func(tx app.Tx) error { return tx.ReleaseLease(uref) }))
	busy, _ := holding(t, st, "m-due-busy", false)
	queued := newCall(t, busy, "c-busy", domain.Op{Kind: "fs.stat"}, kernel.LeaseRef{}, now.Add(time.Hour))
	must(t, "create queued call", do(t, st, func(tx app.Tx) error { return tx.CreateCall(queued) }))
	deferred, _ := holding(t, st, "m-due-deferred", false)
	order, _, err := domain.NewDeferredCall("c-order", deferred, domain.Op{Kind: "process.release"}, now)
	must(t, "new order", err)
	must(t, "create order", do(t, st, func(tx app.Tx) error { return tx.CreateCall(order) }))
	revoked, _ := holding(t, st, "m-due-revoked", true)
	must(t, "revoke", do(t, st, func(tx app.Tx) error {
		if _, err := revoked.Revoke(kernel.Principal{Owner: "owner-1"}, now); err != nil {
			return err
		}
		return tx.SaveMachine(revoked, 1)
	}))
	d, err := st.ListDue(ctx, now)
	must(t, "list due", err)
	if !slices.Contains(d.Calls, late.ID()) || slices.Contains(d.Calls, queued.ID()) {
		t.Fatalf("due calls = %v", d.Calls)
	}
	for id, want := range map[kernel.MachineID]bool{m.ID(): true, unended.ID(): true, busy.ID(): true,
		ended.ID(): false, deferred.ID(): false, revoked.ID(): false} {
		if slices.Contains(d.Machines, id) != want {
			t.Errorf("machine %s due %v, want %v (%v)", id, !want, want, d.Machines)
		}
	}
}

func testWakeups(t *testing.T, st Subject) {
	ctx := context.Background()
	wake, stop := st.Subscribe(ctx, "machine.call/c-wake")
	defer stop()
	failed := errors.New("rolled back")
	m := PairedMachine("m-rollback", "owner-1", "fp-rollback")
	err := do(t, st, func(tx app.Tx) error {
		tx.Emit("machine.call/c-wake")
		if err := tx.CreateMachine(m); err != nil {
			return err
		}
		return failed
	})
	wantErr(t, "rolled back Do", err, failed)
	_, _, err = st.GetMachine(ctx, m.ID())
	wantErr(t, "machine after rollback", err, app.ErrNotFound)
	must(t, "emit", do(t, st, func(tx app.Tx) error { tx.Emit("machine.call/c-wake"); return nil }))
	select {
	case <-wake:
	case <-time.After(10 * time.Second):
		t.Fatal("no wake-up after commit")
	}
}

// testPurgeCalls: only ended calls whose end and deadline are both at or
// before the cutoff go, with their body rows and heads, at most limit of
// them; an open call past its deadline and an ended one whose deadline is
// still ahead stay.
func testPurgeCalls(t *testing.T, st Subject) {
	ctx := context.Background()
	m, ref := holding(t, st, "m-purge", false)
	hv := domain.HolderView{Machine: m.ID(), State: domain.StateConnected, Epoch: domain.Epoch(ref.Gen)}
	cut := now.Add(-time.Hour)
	ended := func(id string, deadline, at time.Time) *domain.Call {
		c := newCall(t, m, id, domain.Op{Kind: "exec.run"}, kernel.LeaseRef{}, deadline)
		if _, _, _, err := c.Dispatch(hv, deadline.Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		end := domain.Completed()
		chunks, err := domain.AppendChunks(c, 0, []domain.BodyChunk{{Seq: 1, Data: []byte("out"), End: &end}})
		must(t, "domain append", err)
		if _, err := c.Report(m.ID(), domain.Epoch(ref.Gen), end, at); err != nil {
			t.Fatal(err)
		}
		must(t, "create "+id, do(t, st, func(tx app.Tx) error {
			return errors.Join(tx.CreateCall(c), tx.AppendChunks(c.ID(), 0, ref, chunks), tx.SaveCall(c, 1))
		}))
		return c
	}
	old1 := ended("c-old-1", cut.Add(-time.Minute), cut.Add(-2*time.Minute))
	old2 := ended("c-old-2", cut, cut)
	ahead := ended("c-ahead", cut.Add(time.Second), cut.Add(-time.Minute))
	recent := ended("c-recent", cut.Add(-time.Minute), cut.Add(time.Second))
	open := newCall(t, m, "c-open", domain.Op{Kind: "exec.run"}, kernel.LeaseRef{}, cut.Add(-time.Minute))
	must(t, "create open", do(t, st, func(tx app.Tx) error { return tx.CreateCall(open) }))

	purge := func(limit int) int {
		t.Helper()
		var n int
		must(t, "purge", do(t, st, func(tx app.Tx) (err error) { n, err = tx.PurgeCalls(cut, limit); return err }))
		return n
	}
	if n := purge(1); n != 1 {
		t.Fatalf("purged %d, want the limit 1", n)
	}
	if n := purge(10); n != 1 {
		t.Fatalf("purged %d, want the other old call", n)
	}
	if n := purge(10); n != 0 {
		t.Fatalf("purged %d more", n)
	}
	for _, c := range []*domain.Call{old1, old2} {
		if _, _, err := st.GetCall(ctx, c.ID()); !errors.Is(err, app.ErrNotFound) {
			t.Errorf("purged %s: get err %v, want ErrNotFound", c.ID(), err)
		}
		if body, err := st.ReadBody(ctx, c.ID(), 0, 10); err != nil || len(body) != 0 {
			t.Errorf("purged body %+v %v", body, err)
		}
	}
	for _, c := range []*domain.Call{ahead, recent, open} {
		if _, _, err := st.GetCall(ctx, c.ID()); err != nil {
			t.Errorf("kept %s: %v", c.ID(), err)
		}
	}
	if body, err := st.ReadBody(ctx, recent.ID(), 0, 10); err != nil || len(body) != 1 {
		t.Errorf("kept body %+v, %v", body, err)
	}
}
