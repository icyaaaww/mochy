package loop

import (
	"context"
	"encoding/json"
	activitydata "github.com/mochyai/mochy/internal/activity/data"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	execdomain "github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	domain "github.com/mochyai/mochy/internal/run/domain/loop"
	"github.com/mochyai/mochy/internal/runevent"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/sqlite"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdata "github.com/mochyai/mochy/internal/work/data"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
	"io"
	"log/slog"
	"sync"
	"testing"
)

// streamed is an attempt whose stream OpenStream opened on one root
// execution of a fresh SQLite store, so its events go through the real
// writes. events reads what a follower sees live now.
func streamed(t *testing.T, clock kernel.Clock) (a *attempt, events func() []runevent.Event) {
	t.Helper()
	migs := []store.Migrations{workdata.Migrations(), executiondata.Migrations(), activitydata.Migrations()}
	db, err := sqlite.Open(t.Context(), matrix.Storage(t, store.EngineSQLite, migs), migs)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	kinds := func(workdomain.KindName) (workdomain.KindSpec, error) { return workdomain.KindSpec{}, nil }
	ws := workdata.New(db, workdata.Options{Kinds: kinds})
	es, err := executiondata.New(db, executiondata.BatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	exec, err := execapp.New(execapp.Deps{Tx: db, Bind: es.Bind, Leases: db.Leases(), Holds: db.Process(),
		Batcher: es.Batcher(), Tail: es, Hints: db.Hints(), Work: workapp.NewQueue(ws, clock), Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	// t.Context is canceled before cleanup. Let the final flush finish before closing db.
	ctx := t.Context()
	var batch sync.WaitGroup
	batchErr := make(chan error, 1)
	batch.Go(func() { batchErr <- es.Batcher().Run(ctx) })
	t.Cleanup(func() {
		batch.Wait()
		if err := <-batchErr; err != nil {
			t.Errorf("batcher: %v", err)
		}
	})
	const root kernel.ExecID = "rx1"
	if _, _, err := exec.Start(ctx, execapp.StartCmd{ID: root, Kind: execdomain.KindRun,
		Delivery: execdomain.Foreground, Work: "item", Owner: "o1", Branch: "b1", RootRun: "r1"}); err != nil {
		t.Fatal(err)
	}
	var lease kernel.LeaseRef
	if err := db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		lease, err = storetest.Take(t, db, tx, kernel.WriterKey("b1"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	d := &Driver{w: NewWrites(Stores{Tx: db, Leases: db.Leases(), Clock: clock, Exec: exec, Activity: activitydata.New(db).Bind}),
		log: slog.New(slog.NewTextHandler(io.Discard, nil)), clock: clock}
	w := Write{Ref: domain.AttemptRef{Run: "r1", Lease: lease}, Owner: "o1", Branch: "b1", Exec: root}
	ref, err := d.w.OpenStream(ctx, w, 1, Resume{})
	if err != nil {
		t.Fatal(err)
	}
	a = &attempt{d: d, ref: ref.Ref, round: domain.Open("n1")}
	events = func() []runevent.Event {
		cs := exec.Hub().After(root, kernel.Cursor{})
		var out []runevent.Event
		for _, c := range cs {
			if c.Kind != execdomain.ChunkData {
				continue
			}
			var ev runevent.Event
			if err := json.Unmarshal(c.Payload, &ev); err != nil {
				t.Fatal(err)
			}
			out = append(out, ev)
		}
		return out
	}
	return a, events
}
