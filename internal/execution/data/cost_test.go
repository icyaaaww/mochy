package data_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// costMeter counts the Txs the cost tests watch.
var costMeter storetest.Meter

func TestCost(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		fn   func(*testing.T, *env)
	}{
		{"FlushStatementsIgnoreRows", testFlushStatementsIgnoreRows},
		{"ReadsIgnoreRunLength", testReadsIgnoreRunLength},
		{"TakeoverHeadCostIgnoresRounds", testTakeoverHeadCostIgnoresRounds},
	}
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) { c.fn(t, newEnv(t, db)) })
		}
	}, matrix.Wrap(costMeter.Wrap))
}

// flushCost writes per chunks to each of streams new streams and returns
// what the one Flush that carries them costs.
func flushCost(t *testing.T, e *env, streams, per int) storetest.MeterCounts {
	t.Helper()
	b := e.st.Batcher()
	var results []<-chan error
	for range streams {
		id, l := openedOn(t, e, b)
		cs := make([]domain.Chunk, per)
		for i := range cs {
			cs[i] = data(int64(2+i), l.Gen, 1, fmt.Sprint("chunk", i))
		}
		results = append(results, b.Write(id, l, cs))
	}
	before := costMeter.Counts()
	must(t, "flush", b.Flush(costMeter.Watch(bg)))
	cost := costMeter.Counts().Sub(before)
	for i, r := range results {
		must(t, fmt.Sprint("stream ", i), result(t, "write", r))
	}
	return cost
}

// testFlushStatementsIgnoreRows (perf#64, old TestAppendEventBatch): a
// flush is one Tx whose statements are the same whether it carries 1 chunk
// or 60 per stream; the cost follows the streams, not the rows.
func testFlushStatementsIgnoreRows(t *testing.T, e *env) {
	few, many := flushCost(t, e, 3, 1), flushCost(t, e, 3, 60)
	if few.Txs != 1 || many.Txs != 1 {
		t.Fatalf("a flush ran %d and %d Txs, want 1", few.Txs, many.Txs)
	}
	if few.Statements != many.Statements {
		t.Fatalf("a flush of 3 chunks ran %d statements and of 180 chunks %d, want the same", few.Statements, many.Statements)
	}
}

// rounds builds a stream of n rounds of per chunks each and returns it
// with the lease of its gen.
func rounds(t *testing.T, e *env, n, per int) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id, l := newStream(t, e)
	cs := []domain.Chunk{genStart(1, l.Gen, 1)}
	for r := 1; r <= n; r++ {
		for i := range per {
			cs = append(cs, data(int64(len(cs)+1), l.Gen, r, fmt.Sprint("r", r, "c", i)))
		}
		cs = append(cs, domain.Chunk{Seq: int64(len(cs) + 1), Gen: l.Gen, Round: r + 1, Kind: domain.ChunkRound, After: kernel.NodeID(fmt.Sprint("n", r))})
	}
	must(t, "build", appendChunks(t, e, id, 0, l, cs...))
	return id, l
}

// readCost runs fn in a watched read Tx and returns its cost.
func readCost(t *testing.T, e *env, fn func(u app.Unit) error) storetest.MeterCounts {
	t.Helper()
	before := costMeter.Counts()
	must(t, "read", e.db.InTx(costMeter.Watch(bg), func(_ context.Context, tx store.Tx) error { return fn(e.st.Bind(tx)) }))
	return costMeter.Counts().Sub(before)
}

func headCost(t *testing.T, e *env, id kernel.ExecID) storetest.MeterCounts {
	t.Helper()
	return readCost(t, e, func(u app.Unit) error {
		_, err := u.Stream().Head(bg, id)
		return err
	})
}

// testReadsIgnoreRunLength (commits-4#53, old
// TestResumeReadsAsManyEventsHoweverLongTheRun): a reader that resumes
// mid-stream reads one batch, and the head read does not grow with the
// data chunks of the run: a stream of 10 rounds of 4 chunks and one of 10
// rounds of 40 cost the same.
func testReadsIgnoreRunLength(t *testing.T, e *env) {
	short, _ := rounds(t, e, 10, 4)
	long, _ := rounds(t, e, 10, 40)
	hs, hl := headCost(t, e, short), headCost(t, e, long)
	if hs != hl {
		t.Fatalf("the head of a run of 54 chunks cost %+v, of 450 chunks %+v, want the same", hs, hl)
	}
	const batch = 25
	for name, id := range map[string]kernel.ExecID{"short": short, "long": long} {
		cost := readCost(t, e, func(u app.Unit) error {
			cs, err := u.Stream().ReadRange(bg, id, 10, batch)
			if err == nil && len(cs) != batch {
				err = fmt.Errorf("read %d chunks, want %d", len(cs), batch)
			}
			return err
		})
		if cost.Statements != 1 || cost.Rows != batch {
			t.Fatalf("resuming %s run cost %+v, want 1 statement and %d rows", name, cost, batch)
		}
	}
}

// testTakeoverHeadCostIgnoresRounds: a takeover continues from the latest
// control chunks, so its head read costs the same after 1 round and after
// 10 and does not grow with the data chunks between them. Planning from an
// old cursor needs every Round mark and is PlanHead's job, not this one.
func testTakeoverHeadCostIgnoresRounds(t *testing.T, e *env) {
	one, _ := rounds(t, e, 1, 3)
	ten, _ := rounds(t, e, 10, 3)
	c1, c10 := headCost(t, e, one), headCost(t, e, ten)
	if c1 != c10 {
		t.Fatalf("the head after 1 round cost %+v and after 10 rounds %+v, want the same", c1, c10)
	}
	if c1.Txs != 1 || c1.Statements == 0 || c1.Rows == 0 {
		t.Fatalf("the head read %+v, want one Tx with statements and rows", c1)
	}
}
