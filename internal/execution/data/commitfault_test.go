package data_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
	"github.com/mochyai/mochy/internal/store/storetest"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// genStarts counts the GenStart chunks of id's stream, by gen.
func genStarts(t *testing.T, e *env, id kernel.ExecID) map[int64]int {
	t.Helper()
	var cs []domain.Chunk
	must(t, "read", do(t, e, func(u app.Unit) error {
		var err error
		cs, err = u.Stream().ReadRange(bg, id, 1, 1000)
		return err
	}))
	out := map[int64]int{}
	for _, c := range cs {
		if c.Kind == domain.ChunkGenStart {
			out[c.Gen]++
		}
	}
	return out
}

// TestOpenAttemptRedoWritesOneGenStart: the Tx that opens a gen fails its
// first COMMIT, rolled back, and InTx runs it again. The stream holds one
// GenStart for the gen and no seq is skipped, and the attempt that comes
// back writes: its chunks reach the stream after the GenStart.
func TestOpenAttemptRedoWritesOneGenStart(t *testing.T) {
	t.Parallel()
	f := &storetest.CommitFault{}
	matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
		e := newEnv(t, db)
		id, l := startRun(t, e)
		before := f.Failed() // f serves both engines' runs
		a, err := e.svc.OpenAttempt(f.Every(bg), id, l, 1, false, nil)
		must(t, "open", err)
		if f.Failed() == before {
			t.Fatal("OpenAttempt never reached a COMMIT, so no fault was injected")
		}
		if got := genStarts(t, e, id); len(got) != 1 || got[l.Gen] != 1 {
			t.Fatalf("GenStarts by gen %v after a redo, want exactly one for gen %d", got, l.Gen)
		}
		must(t, "emit", e.svc.Emit(a, 1, payloads("x")))
		must(t, "flush", e.st.Batcher().Flush(bg))
		if got := payloadsOf(t, e, id); len(got) != 2 || got[1] != "x" {
			t.Fatalf("stream %q, want the GenStart then x", got)
		}
	}, matrix.Fault(f))
}

// TestPurgeSurvivesCommitFault: PurgeEnded's Tx forgets the exec keys of
// the streams it drops. When its COMMIT fails rolled back, and when it
// lands and its acknowledgement is lost, the ended stream is gone after the
// next round, and the stream of an ended execution whose key is still held
// keeps its chunks and its key.
func TestPurgeSurvivesCommitFault(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		fault   func(f *storetest.CommitFault) context.Context
		retried bool
	}{
		{"rolled back", func(f *storetest.CommitFault) context.Context {
			return f.Once(bg, fmt.Errorf("%w: busy at COMMIT", store.ErrRetryable), false, nil)
		}, true},
		{"acknowledgement lost", func(f *storetest.CommitFault) context.Context {
			return f.Once(bg, fmt.Errorf("%w: connection lost after COMMIT", store.ErrCommitUnknown), true, nil)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := &storetest.CommitFault{}
			matrix.Run(t, []store.Migrations{executiondata.Migrations()}, func(t *testing.T, db store.DB) {
				e := newEnv(t, db)
				gone := endedTool(t, e, "done", "a")
				held := endedTool(t, e, "held", "x")
				must(t, "hold the ended tool's key", do(t, e, func(u app.Unit) error {
					_, err := e.hold(t, kernel.ExecFenceKey(held), u)
					return err
				}))
				past := t0.Add(domain.StreamTTL + time.Hour)
				before := f.Failed() // f serves both engines' runs
				_, err := e.svc.PurgeEnded(c.fault(f), past, app.PurgeBatch)
				if n := f.Failed() - before; n != 1 {
					t.Fatalf("%d COMMITs faulted, want 1", n)
				}
				if c.retried && err != nil {
					t.Fatalf("purge after a rolled-back COMMIT: %v, want InTx to redo it", err)
				}
				if !c.retried {
					wantErr(t, "purge whose acknowledgement was lost", err, store.ErrCommitUnknown)
				}
				purge(t, e, past) // the next round finds nothing more of gone
				if n := chunkCount(t, e, gone); n != 0 {
					t.Fatalf("%d chunks of the purged stream left", n)
				}
				if n := chunkCount(t, e, held); n == 0 {
					t.Fatal("purged the stream of an execution whose key is held")
				}
				keys := func(id kernel.ExecID) (n int) {
					must(t, "count keys", do(t, e, func(u app.Unit) error {
						return query.Of(u.Tx()).QueryRow(`SELECT count(*) FROM store_leases WHERE key = ?`, kernel.ExecFenceKey(id)).Scan(&n)
					}))
					return n
				}
				if keys(gone) != 0 || keys(held) != 1 {
					t.Fatalf("lease rows: purged %d, held %d; want 0 and 1", keys(gone), keys(held))
				}
			}, matrix.Fault(f))
		})
	}
}
