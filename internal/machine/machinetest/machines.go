// Package machinetest is the repository contract shared by SQL and app fakes.
package machinetest

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
)

// PairedMachine is a paired machine with every field set.
func PairedMachine(id, owner string, fp domain.Fingerprint) *domain.Machine {
	return domain.RestoreMachine(domain.MachineSnapshot{
		ID: kernel.MachineID(id), Owner: kernel.OwnerID(owner), Origin: domain.OriginPaired,
		PublicKey: []byte("0123456789abcdef0123456789abcdef"), Fingerprint: fp, Name: "laptop",
		Meta:            domain.Metadata{DisplayName: "Laptop", Hostname: "lap", OS: "darwin", DaemonVersion: "1.2", WorkDir: "/Users/me", Shell: "/bin/zsh"},
		Capabilities:    domain.Capabilities{Exec: true, FS: true, Process: true, HTTPRelay: true, OS: "darwin", Arch: "arm64"},
		ProtocolVersion: domain.ProtocolVersion{Major: 1, Minor: 3},
	})
}

func testMachines(t *testing.T, st Subject) {
	ctx := context.Background()
	m := PairedMachine("m-1", "owner-1", "fp-1")
	must(t, "create", do(t, st, func(tx app.Tx) error { return tx.CreateMachine(m) }))
	got, ver, err := st.GetMachine(ctx, m.ID())
	must(t, "get", err)
	if !reflect.DeepEqual(got.Snapshot(), m.Snapshot()) || ver != 1 {
		t.Fatalf("get = %+v v%d, want %+v v1", got.Snapshot(), ver, m.Snapshot())
	}
	dupKey := PairedMachine("m-2", "owner-2", "fp-1")
	for _, tc := range []struct {
		name string
		m    *domain.Machine
	}{{"same id", m}, {"same fingerprint", dupKey}} {
		err := do(t, st, func(tx app.Tx) error { return tx.CreateMachine(tc.m) })
		wantErr(t, "create "+tc.name, err, app.ErrConflict)
	}
	// Local machines have no fingerprint; any number of them coexist.
	for _, inst := range []domain.InstallID{"i-1", "i-2"} {
		lm := domain.NewLocalMachine("owner-1", inst, domain.Metadata{Hostname: "desk"})
		must(t, "create local", do(t, st, func(tx app.Tx) error { return tx.CreateMachine(lm) }))
	}
	list, err := st.ListMachines(ctx, "owner-1")
	must(t, "list", err)
	if len(list) != 3 {
		t.Fatalf("list = %d machines, want 3", len(list))
	}
	if _, err := m.Rename("renamed"); err != nil {
		t.Fatal(err)
	}
	must(t, "save", do(t, st, func(tx app.Tx) error { return tx.SaveMachine(m, 1) }))
	wantErr(t, "save stale", do(t, st, func(tx app.Tx) error { return tx.SaveMachine(m, 1) }), app.ErrConflict)
	got, ver, err = st.GetMachine(ctx, m.ID())
	must(t, "get saved", err)
	if got.Name() != "renamed" || ver != 2 {
		t.Fatalf("saved = %q v%d", got.Name(), ver)
	}
	_, _, err = st.GetMachine(ctx, "m-absent")
	wantErr(t, "get missing", err, app.ErrNotFound)
	testHoldingEnd(t, st, m)
}

// testHoldingEnd: the end is written on its own, at no version, only
// forward, and a save of the machine leaves it as it is.
func testHoldingEnd(t *testing.T, st Subject, m *domain.Machine) {
	ctx := context.Background()
	_, ver, err := st.GetMachine(ctx, m.ID())
	must(t, "get", err)
	end := domain.HoldingEnd{Epoch: 3, At: now}
	must(t, "end", do(t, st, func(tx app.Tx) error { return tx.EndHolding(m.ID(), end) }))
	must(t, "end earlier", do(t, st, func(tx app.Tx) error {
		return tx.EndHolding(m.ID(), domain.HoldingEnd{Epoch: 2, At: now.Add(time.Hour)})
	}))
	got, gver, err := st.GetMachine(ctx, m.ID())
	must(t, "get ended", err)
	if got.HoldingEnded().Epoch != end.Epoch || !got.HoldingEnded().At.Equal(end.At) || gver != ver {
		t.Fatalf("ended %+v v%d, want %+v v%d", got.HoldingEnded(), gver, end, ver)
	}
	if _, err := m.Rename("again"); err != nil {
		t.Fatal(err)
	}
	must(t, "save", do(t, st, func(tx app.Tx) error { return tx.SaveMachine(m, ver) }))
	if got, _, err = st.GetMachine(ctx, m.ID()); err != nil || got.HoldingEnded().Epoch != end.Epoch {
		t.Fatalf("after save ended %+v, %v", got.HoldingEnded(), err)
	}
}

func testHolding(t *testing.T, st Subject) {
	ctx := context.Background()
	m := PairedMachine("m-lease", "owner-1", "fp-lease")
	must(t, "create", do(t, st, func(tx app.Tx) error { return tx.CreateMachine(m) }))
	if h, err := st.Holding(ctx, m.ID()); err != nil || h != (domain.Holding{}) {
		t.Fatalf("never taken = %+v, %v", h, err)
	}
	key := domain.LeaseKey(m.ID())
	_, done := st.Holds.Hold(ctx, key)
	defer done()
	acquire := func() kernel.LeaseRef {
		t.Helper()
		var ref kernel.LeaseRef
		must(t, "acquire", do(t, st, func(tx app.Tx) (err error) { ref, err = tx.AcquireLease(key); return err }))
		return ref
	}
	ref := acquire()
	if h, err := st.Holding(ctx, m.ID()); err != nil || h != (domain.Holding{Epoch: domain.Epoch(ref.Gen), Held: true, Live: true}) {
		t.Fatalf("held = %+v, %v", h, err)
	}
	must(t, "check", do(t, st, func(tx app.Tx) error { return tx.CheckLease(ref) }))
	must(t, "release", do(t, st, func(tx app.Tx) error { return tx.ReleaseLease(ref) }))
	if h, err := st.Holding(ctx, m.ID()); err != nil || h != (domain.Holding{Epoch: domain.Epoch(ref.Gen)}) {
		t.Fatalf("released = %+v, %v", h, err)
	}
	// Soft results: the Tx stays usable after them.
	must(t, "soft lease errors", do(t, st, func(tx app.Tx) error {
		wantErr(t, "release again", tx.ReleaseLease(ref), app.ErrLeaseLost)
		wantErr(t, "check released", tx.CheckLease(ref), app.ErrLeaseLost)
		return nil
	}))
	next := acquire()
	if next.Gen != ref.Gen+1 {
		t.Fatalf("acquire after release gen %d, want %d", next.Gen, ref.Gen+1)
	}
	wantErr(t, "release a superseded gen", do(t, st, func(tx app.Tx) error { return tx.ReleaseLease(ref) }), app.ErrLeaseLost)
	must(t, "fence", do(t, st, func(tx app.Tx) error { return tx.FenceLease(key) }))
	must(t, "fence again", do(t, st, func(tx app.Tx) error { return tx.FenceLease(key) }))
	must(t, "fence never held", do(t, st, func(tx app.Tx) error { return tx.FenceLease("machine/m-never") }))
	must(t, "soft lease errors", do(t, st, func(tx app.Tx) error {
		wantErr(t, "check fenced", tx.CheckLease(next), app.ErrLeaseLost)
		again, err := tx.AcquireLease(key)
		if err == nil && again.Gen <= next.Gen {
			t.Errorf("acquire after fence gen %d, want > %d", again.Gen, next.Gen)
		}
		return err
	}))
}
