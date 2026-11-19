package app_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/testkit"
)

func TestMachineCallsSoak(t *testing.T) {
	if os.Getenv("MOCHY_MACHINE_SOAK") != "1" {
		t.Skip("MOCHY_MACHINE_SOAK=1 runs the two-minute machine workload")
	}
	baseline := runtime.NumGoroutine()
	if !t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		services := [2]*app.Service{w.process("a"), w.process("b")}
		ids := make([]kernel.MachineID, 50)
		for i := range ids {
			id, err := services[0].RegisterLocal(t.Context(), "alice", domain.InstallID(fmt.Sprintf("soak-%d", i)), domain.Metadata{Hostname: "desk"})
			if err != nil {
				t.Fatal(err)
			}
			ids[i] = id
		}
		rng := rand.New(rand.NewPCG(11, 29))
		began := time.Now()
		batches := 0
		for time.Since(began) < 2*time.Minute {
			runSoakBatch(t, w, services, ids, batches, rng)
			batches++
		}
		for _, svc := range services {
			if err := svc.Drain(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		w.clock.Set(w.clock.Now().Add(2*time.Hour + domain.CallRetention))
		count := func() int {
			var n int
			if err := w.sql.db.Read(t.Context(), func(_ context.Context, s store.Snapshot) error {
				return query.Of(s).QueryRow("SELECT count(*) FROM machine_calls").Scan(&n)
			}); err != nil {
				t.Fatal(err)
			}
			return n
		}
		for n := count(); n > 0; {
			if err := services[0].Sweep(t.Context()); err != nil {
				t.Fatal(err)
			}
			next := count()
			if next >= n {
				t.Fatalf("sweep kept %d calls", next)
			}
			n = next
		}
		t.Logf("%d batches, %d calls in %v; retained calls=0", batches, batches*1000, time.Since(began))
	}) {
		return
	}
	testkit.Eventually(t, "soak goroutines returned", testkit.Patience, func() bool { return runtime.NumGoroutine() <= baseline })
}

type soakMachine struct {
	id      kernel.MachineID
	holder  int
	epoch   domain.Epoch
	conn    *conn
	mode    int
	calls   []domain.CallID
	results []<-chan streamResult
}

func runSoakBatch(t *testing.T, w *world, svcs [2]*app.Service, ids []kernel.MachineID, batch int, rng *rand.Rand) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	var holders sync.WaitGroup
	defer func() { cancel(); holders.Wait() }()
	hold := func(m *soakMachine) {
		svc, id, epoch := svcs[m.holder], m.id, m.epoch
		holders.Go(func() { _ = svc.KeepHolding(ctx, id, epoch) }) // cleanup cancels the holder loop
	}
	machines := make([]soakMachine, len(ids))
	for i, id := range ids {
		m := &machines[i]
		*m = soakMachine{id: id, holder: rng.IntN(2), mode: rng.IntN(4), conn: &conn{}}
		m.epoch = w.connect(svcs[m.holder], id, m.conn)
		hold(m)
		for j := range 20 {
			call := domain.CallID(fmt.Sprintf("batch-%d-machine-%d-call-%d", batch, i, j))
			req := app.InvokeRequest{Owner: "alice", Machine: id, CallID: call, Op: domain.Op{Kind: "exec.run"}, Deadline: w.clock.Now().Add(time.Hour)}
			if j%2 == 0 {
				req.Op.Kind = "fs.read"
			}
			m.calls = append(m.calls, call)
			m.results = append(m.results, streamAsync(t, svcs[1-m.holder], req))
		}
	}
	for i := range machines {
		m := &machines[i]
		waitSent(t, m.conn, 20)
		for _, call := range m.calls {
			if err := svcs[m.holder].ReceiveFrame(t.Context(), m.conn, frame(m.id, m.epoch, call, 1, string(call)+"/first", nil)); err != nil {
				t.Fatal(err)
			}
		}
		if m.mode >= 2 {
			if err := svcs[m.holder].Disconnect(t.Context(), m.id, m.epoch); err != nil {
				t.Fatal(err)
			}
		}
	}
	w.clock.Set(w.clock.Now().Add(grace / 2))
	for i := range machines {
		m := &machines[i]
		if m.mode == 1 || m.mode == 2 {
			m.holder = 1 - m.holder
			m.conn = &conn{}
			m.epoch = w.reconnect(svcs[m.holder], m.id, m.conn, m.calls...)
			hold(m)
		}
	}
	w.clock.Set(w.clock.Now().Add(grace))
	if err := svcs[0].Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i := range machines {
		m := &machines[i]
		if m.mode != 3 {
			for _, call := range m.calls {
				// The ACK was lost in the blip: the daemon resends its first chunk.
				for _, f := range []domain.Frame{frame(m.id, m.epoch, call, 1, string(call)+"/first", nil), frame(m.id, m.epoch, call, 2, "/last", completed())} {
					if err := svcs[m.holder].ReceiveFrame(t.Context(), m.conn, f); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		for j, result := range m.results {
			select {
			case got := <-result:
				if got.err != nil {
					t.Fatalf("%s: %v", m.calls[j], got.err)
				}
				data, end := checkBody(t, got.chunks)
				want := string(m.calls[j]) + "/first"
				outcome := domain.Lost()
				if m.mode != 3 {
					want += "/last"
					outcome = domain.Completed()
				}
				if data != want || end != outcome {
					t.Fatalf("%s: body %q ends %+v, want %q %+v", m.calls[j], data, end, want, outcome)
				}
				if call := w.call(m.calls[j]); !call.Ended() || call.Outcome() != outcome {
					t.Fatalf("%s terminal: %+v", m.calls[j], call.Snapshot())
				}
			case <-time.After(testkit.Patience):
				t.Fatalf("%s did not terminate", m.calls[j])
			}
		}
	}
	for _, svc := range svcs {
		if err := svc.Drain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}
