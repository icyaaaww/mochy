package app_test

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/machine/app"
	machinesql "github.com/mochyai/mochy/internal/machine/data/sql"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
)

type streamResult struct {
	chunks []domain.BodyChunk
	err    error
}

func streamAsync(t *testing.T, svc *app.Service, req app.InvokeRequest) <-chan streamResult {
	t.Helper()
	done := make(chan streamResult, 1)
	go func() {
		var result streamResult
		for chunk, err := range svc.Invoke(t.Context(), req) {
			if err != nil {
				result.err = err
				break
			}
			result.chunks = append(result.chunks, chunk)
		}
		done <- result
	}()
	return done
}

// checkBody requires a body to run from seq 1 without a gap and to end
// exactly once, on its last chunk. It returns the data and the outcome.
func checkBody(t *testing.T, chunks []domain.BodyChunk) (string, domain.Outcome) {
	t.Helper()
	var data string
	ends := 0
	for i, ch := range chunks {
		if ch.Seq != kernel.Seq(i+1) {
			t.Fatalf("chunk %d has seq %d", i, ch.Seq)
		}
		data += string(ch.Data)
		if ch.End != nil {
			ends++
		}
	}
	if ends != 1 || chunks[len(chunks)-1].End == nil {
		t.Fatalf("body has %d Ends: %+v", ends, chunks)
	}
	return data, *chunks[len(chunks)-1].End
}

func requireOneEnd(t *testing.T, done <-chan streamResult) {
	t.Helper()
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		checkBody(t, got.chunks)
	case <-time.After(testkit.Patience):
		t.Fatal("call did not terminate")
	}
}

func TestCallTerminalRaces(t *testing.T) {
	for _, kind := range []string{"settle", "deadline", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			matrix.Reopen(t, []store.Migrations{machinesql.Migrations()}, "", func(t *testing.T, open func(*testing.T) store.DB) {
				w := newSQLWorld(t, open)
				a, b := w.process("holder"), w.process("caller")
				id := w.local(a)
				c := &conn{}
				epoch := w.connect(a, id, c)
				w.hold(a, id, epoch)
				req := execReq("terminal-race", id)
				req.Deadline = t0.Add(time.Hour)
				done := streamAsync(t, b, req)
				waitSent(t, c, 1)
				var compete func() error
				switch kind {
				case "settle":
					if err := a.Disconnect(t.Context(), id, epoch); err != nil {
						t.Fatal(err)
					}
					w.clock.Set(t0.Add(grace))
					compete = func() error { return b.Sweep(t.Context()) }
				case "cancel":
					compete = func() error { return b.CancelCall(t.Context(), req.CallID) }
				case "deadline":
					// The holder's lease is live, so the report is stored unless the sweep ends the call first.
					compete = func() error {
						w.clock.Set(req.Deadline)
						return b.Sweep(t.Context())
					}
				}
				gate := make(chan struct{})
				competed, reported := make(chan error, 1), make(chan error, 1)
				go func() { <-gate; competed <- compete() }()
				go func() {
					<-gate
					reported <- a.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed()))
				}()
				close(gate)
				if err := <-competed; err != nil && !errors.Is(err, app.ErrConflict) {
					t.Fatal(err)
				}
				reportErr := <-reported
				if reportErr != nil && !errors.Is(reportErr, app.ErrConflict) && !errors.Is(reportErr, app.ErrLeaseLost) {
					t.Fatal(reportErr)
				}
				if errors.Is(reportErr, app.ErrConflict) {
					// A rejected report is unacked. The daemon resends the same frame.
					if err := a.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed())); err != nil {
						t.Fatal(err)
					}
				}
				requireOneEnd(t, done)
				call := w.call(req.CallID)
				if !call.Ended() {
					t.Fatal("call not terminal")
				}
				outcome := call.Outcome()
				if err := a.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed())); err != nil {
					t.Fatal(err)
				}
				if got := w.call(req.CallID).Outcome(); got != outcome {
					t.Fatalf("terminal changed: %+v -> %+v", outcome, got)
				}
				body, err := w.sql.read.ReadBody(t.Context(), req.CallID, 0, 100)
				if err != nil {
					t.Fatal(err)
				}
				ends := 0
				for i, ch := range body {
					if ch.Seq != kernel.Seq(i+1) {
						t.Fatalf("stored seq %d", ch.Seq)
					}
					if ch.End != nil {
						ends++
					}
				}
				if ends > 1 {
					t.Fatalf("%d stored Ends", ends)
				}
			})
		})
	}
}

// The daemon's End reaches a holder whose reader is still in memory after the
// sweep settled the call (the grace ran out meanwhile). The reader has the
// End, so the frame is acked and the connection stays: a refused frame would
// make the daemon redial and resend it to a waiter that is gone.
func TestEndForASettledCallIsAcked(t *testing.T) { onEngines(t, testEndForASettledCallIsAcked) }

func testEndForASettledCallIsAcked(t *testing.T, w *world) {
	a := w.process("holder")
	id := w.local(a)
	c := &conn{}
	epoch := w.connect(a, id, c)
	req := execReq("settled-then-ended", id)
	req.Deadline = t0.Add(time.Hour)

	// The reader stops after its first chunk, so the waiter stays registered.
	first, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	t.Cleanup(unblock)
	done := make(chan streamResult, 1)
	go func() {
		var result streamResult
		for chunk, err := range a.Invoke(t.Context(), req) {
			if err != nil {
				result.err = err
				break
			}
			result.chunks = append(result.chunks, chunk)
			if len(result.chunks) == 1 {
				close(first)
				<-release
			}
		}
		done <- result
	}()
	waitSent(t, c, 1)
	if err := a.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "partial", nil)); err != nil {
		t.Fatal(err)
	}
	<-first

	if err := a.Disconnect(t.Context(), id, epoch); err != nil {
		t.Fatal(err)
	}
	w.clock.Set(t0.Add(grace))
	if err := a.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if call := w.call(req.CallID); !call.Ended() || call.Outcome() != domain.Lost() {
		t.Fatalf("the sweep left the call %+v", call.Snapshot())
	}

	if err := a.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 2, "", completed())); err != nil {
		t.Fatalf("the End of a settled call: %v", err)
	}
	if _, _, acks, closed := c.snapshot(); len(acks) != 2 || acks[1].Seq != 2 || acks[1].Drop || closed != 0 {
		t.Fatalf("acks %+v, connection closed with %v", acks, closed)
	}
	unblock()
	requireOneEnd(t, done)
}

type beforeAppend struct {
	app.Tx
	before func()
}

func (tx beforeAppend) AppendChunks(id domain.CallID, seq kernel.Seq, lease kernel.LeaseRef, chunks []domain.BodyChunk) error {
	tx.before()
	return tx.Tx.AppendChunks(id, seq, lease, chunks)
}

func TestHolderLostMidBatchResendsOnce(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		paused, release := make(chan struct{}), make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		t.Cleanup(unblock)
		pause := sync.OnceFunc(func() { close(paused); <-release })
		a := w.service("a", func(cfg *app.Config) {
			bind := cfg.Bind
			cfg.Bind = func(tx store.Tx) app.Tx { return beforeAppend{bind(tx), pause} }
		})
		b, c := w.process("next"), w.process("caller")
		id := w.local(a)
		old := &conn{}
		w.hold(a, id, w.connect(a, id, old))
		done := streamAsync(t, c, execReq("fenced-batch", id))
		waitSent(t, old, 1)
		reported := make(chan error, 1)
		go func() {
			reported <- a.ReceiveFrame(t.Context(), old, frame(id, 1, "fenced-batch", 1, "once", completed()))
		}()
		<-paused
		next := &conn{}
		epoch := w.reconnect(b, id, next, "fenced-batch")
		unblock()
		if err := <-reported; !errors.Is(err, app.ErrLeaseLost) {
			t.Fatalf("fenced batch: %v", err)
		}
		if _, _, acks, _ := old.snapshot(); len(acks) != 0 {
			t.Fatalf("fenced batch acked: %+v", acks)
		}
		if w.appends() != 0 {
			t.Fatal("fenced batch stored")
		}
		for range 2 {
			if err := b.ReceiveFrame(t.Context(), next, frame(id, epoch, "fenced-batch", 1, "once", completed())); err != nil {
				t.Fatal(err)
			}
		}
		requireOneEnd(t, done)
		if w.appends() != 1 {
			t.Fatalf("resend stored %d times", w.appends())
		}
	})
}

type beforeSave struct {
	app.Tx
	before func(*domain.Call)
}

func (tx beforeSave) SaveCall(c *domain.Call, version int64) error {
	tx.before(c)
	return tx.Tx.SaveCall(c, version)
}

// cancelRace makes the holder's save of an ended call lose its version
// check: once armed, the first such save is preceded by a cancel of the call
// that another process commits. SaveCall stands in for the report's save,
// since a report is the only thing that saves a call as ended there.
type cancelRace struct {
	armed atomic.Bool
	once  sync.Once
	fired chan struct{}
	err   error
}

func newCancelRace() *cancelRace { return &cancelRace{fired: make(chan struct{})} }

func (r *cancelRace) config(t *testing.T, canceller *app.Service) func(*app.Config) {
	return func(cfg *app.Config) {
		bind := cfg.Bind
		cfg.Bind = func(tx store.Tx) app.Tx {
			return beforeSave{bind(tx), func(c *domain.Call) {
				if r.armed.Load() && c.Ended() {
					r.once.Do(func() {
						r.err = canceller.CancelCall(t.Context(), c.ID())
						close(r.fired)
					})
				}
			}}
		}
	}
}

// require fails unless the cancel committed before the report's save, so a
// test that passes did race the two.
func (r *cancelRace) require(t *testing.T) {
	t.Helper()
	select {
	case <-r.fired:
	default:
		t.Fatal("no cancel committed before the report's save, so nothing was raced")
	}
	if r.err != nil {
		t.Fatalf("cancel: %v", r.err)
	}
}

// The holder stores a report while another process commits a cancel of the
// same call, so the report's save loses its version check. The frame is
// judged again against the cancelled row and stored: it is acked, the call
// ends once with the daemon's result, and the connection is left alone, since
// the daemon would only redial to resend a frame this process could store. On
// PG only: SQLite never lets the cancel commit while the report's transaction
// is open.
func TestReportThatLosesToACancelIsStoredNotRefused(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		canceller := w.process("canceller")
		race := newCancelRace()
		holder := w.service("holder", race.config(t, canceller))
		id := w.local(holder)
		c := &conn{}
		epoch := w.connect(holder, id, c)
		w.hold(holder, id, epoch)
		req := execReq("cancel-wins", id)
		req.Deadline = t0.Add(time.Hour)
		done := streamAsync(t, canceller, req)
		waitSent(t, c, 1)

		race.armed.Store(true)
		if err := holder.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed())); err != nil {
			t.Fatalf("report that lost to a cancel: %v", err)
		}
		race.armed.Store(false)
		race.require(t)
		if _, _, acks, closed := c.snapshot(); len(acks) != 1 || acks[0].Seq != 1 || acks[0].Drop || closed != 0 {
			t.Fatalf("acks %+v, connection closed with %v", acks, closed)
		}
		requireOneEnd(t, done)
		if call := w.call(req.CallID); !call.Ended() || call.Outcome() != domain.Completed() {
			t.Fatalf("call %+v", call.Snapshot())
		}
		if w.appends() != 1 {
			t.Fatalf("report stored %d times", w.appends())
		}
	})
}

// The same race when the reader is in the holder's own process: the body
// goes to a memory waiter, and the End is delivered before its report
// commits. A report that loses to a cancel is judged again and ends the
// call, like a stored one; the reader has its End already, and a refused
// frame would close the connection for a daemon resend that finds the
// waiter gone.
func TestMemoryReportThatLosesToACancelEndsTheCall(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		canceller := w.process("canceller")
		race := newCancelRace()
		holder := w.service("holder", race.config(t, canceller))
		id := w.local(holder)
		c := &conn{}
		epoch := w.connect(holder, id, c)
		w.hold(holder, id, epoch)
		req := execReq("memory-cancel-wins", id)
		req.Deadline = t0.Add(time.Hour)
		done := streamAsync(t, holder, req)
		waitSent(t, c, 1)

		race.armed.Store(true)
		if err := holder.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed())); err != nil {
			t.Fatalf("report that lost to a cancel: %v", err)
		}
		race.armed.Store(false)
		race.require(t)
		if _, _, acks, closed := c.snapshot(); len(acks) != 1 || acks[0].Seq != 1 || acks[0].Drop || closed != 0 {
			t.Fatalf("acks %+v, connection closed with %v", acks, closed)
		}
		requireOneEnd(t, done)
		if call := w.call(req.CallID); !call.Ended() || call.Outcome() != domain.Completed() {
			t.Fatalf("call %+v", call.Snapshot())
		}
		if w.appends() != 0 {
			t.Fatalf("a memory-delivered body was stored %d times", w.appends())
		}
	})
}

// The reader's deadline passes while the holder's report commits first, so the
// settle's save loses its version check. The settle reads the row again, finds
// it ended with the daemon's result and has nothing left to do: the reader gets
// that End, not a conflict. On PG only: SQLite never lets the report commit
// while the settle's transaction is open.
func TestDeadlineSettleThatLosesToAReportEndsTheStream(t *testing.T) {
	t.Run("pg", func(t *testing.T) {
		w := pgWorld(t)
		holder := w.process("holder")
		id := w.local(holder)
		c := &conn{}
		epoch := w.connect(holder, id, c)
		w.hold(holder, id, epoch)
		req := execReq("report-before-deadline-settle", id)
		req.Deadline = t0.Add(time.Hour)

		var (
			once     sync.Once
			fired    = make(chan struct{})
			reported error
		)
		caller := w.service("caller", func(cfg *app.Config) {
			bind := cfg.Bind
			cfg.Bind = func(tx store.Tx) app.Tx {
				return beforeSave{bind(tx), func(call *domain.Call) {
					if !call.Ended() {
						return
					}
					once.Do(func() {
						reported = holder.ReceiveFrame(t.Context(), c, frame(id, epoch, req.CallID, 1, "result", completed()))
						close(fired)
					})
				}}
			}
		})
		done := streamAsync(t, caller, req)
		waitSent(t, c, 1)

		w.clock.Set(req.Deadline)
		requireOneEnd(t, done)
		select {
		case <-fired:
		default:
			t.Fatal("no report committed before the settle's save, so nothing was raced")
		}
		if reported != nil {
			t.Fatalf("report: %v", reported)
		}
		if call := w.call(req.CallID); !call.Ended() || call.Outcome() != domain.Completed() {
			t.Fatalf("call %+v", call.Snapshot())
		}
		if w.appends() != 1 {
			t.Fatalf("report stored %d times", w.appends())
		}
	})
}
