package data_test

import (
	"context"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// openedKind is openedStream for a stream of kind k on b.
func openedKind(t *testing.T, e *env, b *executiondata.Batcher, k domain.Kind) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, k)
	return id, l
}

// running starts b's Run loop until the test ends.
func running(t *testing.T, b *executiondata.Batcher) {
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

// waitTail waits until id's durable tail reaches n.
func waitTail(t *testing.T, e *env, id kernel.ExecID, n int64) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); tail(t, e, id) < n; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("tail of %s stayed at %d, want %d", id, tail(t, e, id), n)
		}
	}
}

// testBatchRunsAtCut: with RunsAtCut, the period flushes tool and command
// streams as before but leaves a run stream's chunks for its cut, which
// writes them in the caller's Tx.
func testBatchRunsAtCut(t *testing.T, e *env) {
	st, err := executiondata.New(e.db, executiondata.BatchOptions{Period: 5 * time.Millisecond, RunsAtCut: true})
	must(t, "store", err)
	b := st.Batcher()
	run, lr := openedKind(t, e, b, domain.KindRun)
	tool, lt := openedKind(t, e, b, domain.KindTool)
	cmd, lc := openedKind(t, e, b, domain.KindCommand)
	rr := b.Write(run, lr, []domain.Chunk{data(2, lr.Gen, 1, "r")})
	b.Write(tool, lt, []domain.Chunk{data(2, lt.Gen, 1, "t")})
	b.Write(cmd, lc, []domain.Chunk{data(2, lc.Gen, 1, "c")})
	running(t, b)
	waitTail(t, e, tool, 2)
	waitTail(t, e, cmd, 2)
	time.Sleep(50 * time.Millisecond) // ten periods
	if n := tail(t, e, run); n != 1 {
		t.Fatalf("run stream flushed by the period: tail %d", n)
	}
	pendingAnswer(t, "run write before its cut", rr)
	must(t, "cut into a Tx", do(t, e, func(u app.Unit) error {
		cs, expected, err := b.Cut(u.Tx(), run)
		if err != nil {
			return err
		}
		return u.Stream().Append(bg, run, expected, lr, cs)
	}))
	must(t, "run write", result(t, "run write", rr))
	if n := tail(t, e, run); n != 2 {
		t.Fatalf("run tail after its cut %d, want 2", n)
	}
}

// testBatchRunsAtCutEarly: a run stream's queue is flushed before its cut
// once it holds half the LiveHub's window of chunks, or a flush's byte
// budget, so neither the window nor one cut Tx grows without bound.
func testBatchRunsAtCutEarly(t *testing.T, e *env) {
	st, err := executiondata.New(e.db, executiondata.BatchOptions{Period: 5 * time.Millisecond, RunsAtCut: true})
	must(t, "store", err)
	b := st.Batcher()
	id, l := openedKind(t, e, b, domain.KindRun)
	n := int64(app.LiveWindow / 2)
	for s := int64(2); s <= n; s++ {
		b.Write(id, l, []domain.Chunk{data(s, l.Gen, 1, "x")})
	}
	running(t, b)
	time.Sleep(50 * time.Millisecond)
	if got := tail(t, e, id); got != 1 {
		t.Fatalf("flushed below the threshold: tail %d", got)
	}
	b.Write(id, l, []domain.Chunk{data(n+1, l.Gen, 1, "x")})
	waitTail(t, e, id, n+1)

	big, err := executiondata.New(e.db, executiondata.BatchOptions{Period: 5 * time.Millisecond, RunsAtCut: true, MaxBytes: 10})
	must(t, "store", err)
	bb := big.Batcher()
	id2, l2 := openedKind(t, e, bb, domain.KindRun)
	bb.Write(id2, l2, []domain.Chunk{data(2, l2.Gen, 1, "12345678")})
	running(t, bb)
	time.Sleep(50 * time.Millisecond)
	if got := tail(t, e, id2); got != 1 {
		t.Fatalf("flushed below the byte budget: tail %d", got)
	}
	// Over the budget, the period flushes until the queue is under it
	// again; the rest waits for the cut.
	bb.Write(id2, l2, []domain.Chunk{data(3, l2.Gen, 1, "12345678")})
	waitTail(t, e, id2, 2)
}
