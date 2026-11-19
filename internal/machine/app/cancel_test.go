package app_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mochyai/mochy/internal/machine/app"
	"github.com/mochyai/mochy/internal/machine/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/testkit"
)

// Port of TestRPC_CancelOfOpWithoutOutputReturnsAtOnce (main #160): a
// call whose consumer's ctx ends gets a cancel sent to the machine,
// whatever its op, and Invoke returns ctx.Err() at once, though the
// machine never answers and the cancel itself blocks on a silent
// connection. The call row is CancelRequested.
func TestInvokeCancelReturnsAtOnce(t *testing.T) {
	for _, tt := range []struct {
		op   domain.OpKind
		call domain.CallID
	}{{"fs.read", "cx1"}, {"httprelay.request", "cx2"}} {
		op, call := tt.op, tt.call
		t.Run(string(op), func(t *testing.T) {
			w := newWorld(t)
			a := w.process("pa")
			id := w.local(a)
			req := app.InvokeRequest{Owner: "alice", Machine: id, CallID: call, Op: domain.Op{Kind: op}, Deadline: t0.Add(time.Minute)}
			if op == "httprelay.request" {
				holdRelayCaller(w)
				req.Caller = relayCaller
			}
			gate := make(chan struct{})
			defer close(gate)
			c := &conn{cancelGate: gate, cancelled: make(chan domain.CallID, 4)}
			w.connect(a, id, c)
			ctx, cancel := context.WithCancel(context.Background())
			res := make(chan error, 1)
			go func() {
				_, _, err := collect(a.Invoke(ctx, req))
				res <- err
			}()
			waitSent(t, c, 1)
			cancel()
			select {
			case err := <-res:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("err = %v, want context.Canceled", err)
				}
			case <-time.After(time.Second):
				t.Fatal("a cancelled call waited on the silent machine")
			}
			select {
			case got := <-c.cancelled:
				if got != call {
					t.Fatalf("cancel sent for %s", got)
				}
			case <-time.After(time.Second):
				t.Fatal("no cancel was sent")
			}
			if _, cancels, _, _ := c.snapshot(); len(cancels) != 1 {
				t.Fatalf("cancels %v, want one", cancels)
			}
			if st := w.call(call).State(); st != domain.CallCancelRequestedState {
				t.Fatalf("state %v, want CancelRequested", st)
			}
		})
	}
}

// blockedNext holds the next transaction until the consumer has returned.
type blockedNext struct {
	procAtomic
	next    *atomic.Bool
	release <-chan struct{}
}

func (d blockedNext) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, opts ...store.TxOption) error {
	if d.next.CompareAndSwap(true, false) {
		<-d.release
	}
	return d.procAtomic.InTx(ctx, fn, opts...)
}

// A consumer that stops reading at the End chunk, as execenv's collect
// does, has seen the call end: no cancel goes to the machine. On the
// memory path the End reaches the consumer before its report commits;
// here the report is held, so a cancel would commit first, and it failed
// the report.
func TestConsumerStoppingAtEndSendsNoCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		release := make(chan struct{})
		unblock := sync.OnceFunc(func() { close(release) })
		t.Cleanup(unblock)
		tx := blockedNext{release: release, procAtomic: procAtomic{s: w.store, proc: "pa"}, next: &atomic.Bool{}}
		a := w.service("pa", func(cfg *app.Config) { cfg.Tx, cfg.Bind = tx, tx.bind })
		id := w.local(a)
		c := &conn{cancelled: make(chan domain.CallID, 4)}
		reported := make(chan error, 1)
		c.onCall = func(sc sentCall) {
			_ = a.ReceiveFrame(context.Background(), c, frame(id, sc.Epoch, sc.ID, 1, "out", nil))
			tx.next.Store(true) // the report of the End
			reported <- a.ReceiveFrame(context.Background(), c, frame(id, sc.Epoch, sc.ID, 2, "", completed()))
		}
		w.connect(a, id, c)
		for ch, err := range a.Invoke(context.Background(), execReq("ce1", id)) {
			if err != nil {
				t.Fatal(err)
			}
			if ch.End != nil {
				break
			}
		}
		// Every goroutine the consumer's departure started has run to its end
		// or waits on the held report; a cancel would be sent by now.
		synctest.Wait()
		select {
		case got := <-c.cancelled:
			t.Fatalf("cancel sent for %s after the consumer read its End", got)
		default:
		}
		unblock()
		if err := <-reported; err != nil {
			t.Fatalf("the End was not stored: %v", err)
		}
		if got := w.call("ce1").Outcome(); got != domain.Completed() {
			t.Fatalf("outcome %+v", got)
		}
	})
}

// logRecords hands every record logged to out; a full channel drops it.
type logRecords struct{ out chan slog.Record }

func (logRecords) Enabled(context.Context, slog.Level) bool { return true }
func (h logRecords) Handle(_ context.Context, r slog.Record) error {
	select {
	case h.out <- r:
	default:
	}
	return nil
}
func (h logRecords) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h logRecords) WithGroup(string) slog.Handler      { return h }

// The cancel of a call whose consumer left runs on its own goroutine, so
// nobody can return its error: when the cancel cannot reach the machine, the
// failure is logged with the call, and the call is left to its deadline.
func TestAbandonedCallCancelFailureIsLogged(t *testing.T) {
	logs := logRecords{out: make(chan slog.Record, 256)}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })

	w := newWorld(t)
	a := w.process("pa")
	id := w.local(a)
	errReset := errors.New("connection reset")
	c := &conn{cancelErr: errReset}
	w.connect(a, id, c)
	ctx, cancel := context.WithCancel(context.Background())
	consumed := make(chan struct{})
	go func() {
		defer close(consumed)
		collect(a.Invoke(ctx, execReq("cl1", id)))
	}()
	waitSent(t, c, 1)
	cancel()
	<-consumed

	timeout := time.After(testkit.Patience)
	for {
		select {
		case r := <-logs.out:
			var call, err any
			r.Attrs(func(at slog.Attr) bool {
				switch at.Key {
				case "call_id":
					call = at.Value.Any()
				case "err":
					err = at.Value.Any()
				}
				return true
			})
			if call != domain.CallID("cl1") {
				continue
			}
			if e, _ := err.(error); r.Level != slog.LevelWarn || !errors.Is(e, errReset) {
				t.Fatalf("logged %v with err %v, want a warning carrying %v", r.Level, err, errReset)
			}
			return
		case <-timeout:
			t.Fatal("the failed cancel of an abandoned call was not logged")
		}
	}
}
