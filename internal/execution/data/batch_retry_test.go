package data_test

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// flakyDB counts write Txs. Armed by lose, it commits the next one and
// reports it failed, as a connection lost after the COMMIT does, after
// running onLost once (the Tx is durable and its caller not yet told); while
// refuse is set, every Tx fails before it runs.
type flakyDB struct {
	store.DB
	txs    atomic.Int64
	lose   atomic.Bool
	refuse atomic.Bool
	onLost func()
}

var errAckLost = errors.New("connection lost after commit")

func (f *flakyDB) InTx(ctx context.Context, fn func(context.Context, store.Tx) error, opts ...store.TxOption) error {
	f.txs.Add(1)
	if f.refuse.Load() {
		return errors.New("database down")
	}
	err := f.DB.InTx(ctx, fn, opts...)
	if err == nil && f.lose.CompareAndSwap(true, false) {
		if hook := f.onLost; hook != nil {
			f.onLost = nil
			hook()
		}
		return errAckLost
	}
	return err
}

// flakyStore is a second store on e's database whose writes go through a
// flakyDB.
func flakyStore(t *testing.T, e *env, o executiondata.BatchOptions) (*executiondata.Store, *flakyDB) {
	t.Helper()
	f := &flakyDB{DB: e.db}
	if o.Period == 0 {
		o.Period = time.Hour
	}
	st, err := executiondata.New(f, o)
	must(t, "store", err)
	return st, f
}

// payloadsOf reads id's whole stream, failing on a seq gap, and returns
// each chunk's payload.
func payloadsOf(t *testing.T, e *env, id kernel.ExecID) []string {
	t.Helper()
	var cs []domain.Chunk
	must(t, "read", do(t, e, func(u app.Unit) error {
		var err error
		cs, err = u.Stream().ReadRange(bg, id, 1, 1000)
		return err
	}))
	out := make([]string, len(cs))
	for i, c := range cs {
		if c.Seq != int64(i+1) {
			t.Fatalf("chunk %d has seq %d", i, c.Seq)
		}
		out[i] = string(c.Payload)
	}
	return out
}

// testBatchLostAck (commits-3#38, old 0f2b5d4 EX10): a flush that committed
// but lost its ack is retried with the writes queued since; nothing is
// written twice, the seqs stay consecutive and the stream is not lost.
func testBatchLostAck(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{})
	b := st.Batcher()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	r1 := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "a"), data(3, l.Gen, 1, "b")})
	f.lose.Store(true)
	wantErr(t, "lost ack", b.Flush(bg), errAckLost)
	pendingAnswer(t, "requeued", r1)
	r2 := b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "c")})
	must(t, "retry", b.Flush(bg))
	must(t, "r1", result(t, "r1", r1))
	must(t, "r2", result(t, "r2", r2))
	r3 := b.Write(id, l, []domain.Chunk{data(5, l.Gen, 1, "d")})
	must(t, "later flush", b.Flush(bg))
	must(t, "r3", result(t, "r3", r3))
	if got, want := payloadsOf(t, e, id), []string{"", "a", "b", "c", "d"}; !slices.Equal(got, want) {
		t.Fatalf("stream %q, want %q", got, want)
	}
}

// testBatchLostAckBehindCut: a flush commits and its ack is lost, and
// before the flush hears of it a caller's Tx cuts the writes queued behind
// it and commits. The flush's writes go back to the queue though they are
// durable, with the cut's after them; the next flush finds them there and
// every write is acknowledged, in order, once.
func testBatchLostAckBehindCut(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{})
	b := st.Batcher()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	first := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "a"), data(3, l.Gen, 1, "b")})
	var behind <-chan error
	f.onLost = func() {
		behind = b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "c"), data(5, l.Gen, 1, "d")})
		must(t, "cut behind the flush", e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
			cs, expected, err := b.Cut(tx, id)
			if err != nil || len(cs) == 0 {
				return err
			}
			return st.Bind(tx).Stream().Append(bg, id, expected, l, cs)
		}))
	}
	f.lose.Store(true)
	wantErr(t, "lost ack", b.Flush(bg), errAckLost)
	last := b.Write(id, l, []domain.Chunk{data(6, l.Gen, 1, "e")})
	must(t, "flush", b.Flush(bg))
	for name, r := range map[string]<-chan error{"first": first, "behind": behind, "last": last} {
		must(t, name, result(t, name, r))
	}
	if got, want := payloadsOf(t, e, id), []string{"", "a", "b", "c", "d", "e"}; !slices.Equal(got, want) {
		t.Fatalf("stream %q, want %q", got, want)
	}
}

// testBatchLostAckTwiceAroundCut: the lost ack of testBatchLostAckBehindCut
// happens twice. The first flush commits a and b with its ack lost, a Cut
// commits c and d behind it, and the second flush, of a and the later e,
// commits e with its ack lost as well. The third flush meets a durable
// range, 2 to 6, that holds the cut's c and d between its own a, b and e: it
// finds each of its chunks by its own seq, not by its place in the range, and
// every write is acknowledged, in order, once.
func testBatchLostAckTwiceAroundCut(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{})
	b := st.Batcher()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	first := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "a"), data(3, l.Gen, 1, "b")})
	var behind <-chan error
	f.onLost = func() {
		behind = b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "c"), data(5, l.Gen, 1, "d")})
		must(t, "cut behind the flush", e.db.InTx(bg, func(_ context.Context, tx store.Tx) error {
			cs, expected, err := b.Cut(tx, id)
			if err != nil || len(cs) == 0 {
				return err
			}
			return st.Bind(tx).Stream().Append(bg, id, expected, l, cs)
		}))
		f.lose.Store(true) // the next flush loses its ack too
	}
	f.lose.Store(true)
	wantErr(t, "first lost ack", b.Flush(bg), errAckLost)
	second := b.Write(id, l, []domain.Chunk{data(6, l.Gen, 1, "e")})
	wantErr(t, "second lost ack", b.Flush(bg), errAckLost)
	third := b.Write(id, l, []domain.Chunk{data(7, l.Gen, 1, "f")})
	must(t, "flush", b.Flush(bg))
	for name, r := range map[string]<-chan error{"first": first, "behind": behind, "second": second, "third": third} {
		must(t, name, result(t, name, r))
	}
	if got, want := payloadsOf(t, e, id), []string{"", "a", "b", "c", "d", "e", "f"}; !slices.Equal(got, want) {
		t.Fatalf("stream %q, want %q", got, want)
	}
}

// testBatchForeignPrefix: a durable tail with other content than the
// batch's head is another writer, and the stream is lost.
func testBatchForeignPrefix(t *testing.T, e *env) {
	b := e.st.Batcher()
	id, l := openedStream(t, e)
	r := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "mine"), data(3, l.Gen, 1, "mine2")})
	must(t, "foreign write", appendChunks(t, e, id, 1, l, data(2, l.Gen, 1, "theirs")))
	must(t, "flush", b.Flush(bg))
	wantErr(t, "foreign prefix", result(t, "write", r), domain.ErrStaleGen)
	wantErr(t, "later", result(t, "later", b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "x")})), domain.ErrStaleGen)
	if got := payloadsOf(t, e, id); !slices.Equal(got, []string{"", "theirs"}) {
		t.Fatalf("stream %q", got)
	}
}

// testBatchTailPastBatch: a durable tail past the whole batch that repeats
// the batch at its seqs is the batch's own write, committed behind it by a
// Cut or with its ack lost, so the batch is acknowledged and nothing is
// written twice. Another writer's content at those seqs is the foreign
// prefix case above, and a batch that starts past the durable head leaves a
// gap and stays a conflict.
func testBatchTailPastBatch(t *testing.T, e *env) {
	b := e.st.Batcher()
	id, l := openedStream(t, e)
	r := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "a")})
	must(t, "own write behind", appendChunks(t, e, id, 1, l, data(2, l.Gen, 1, "a"), data(3, l.Gen, 1, "more")))
	must(t, "flush", b.Flush(bg))
	must(t, "write", result(t, "write", r))
	if got := payloadsOf(t, e, id); !slices.Equal(got, []string{"", "a", "more"}) {
		t.Fatalf("stream %q, want a once", got)
	}
	gap := b.Write(id, l, []domain.Chunk{data(5, l.Gen, 1, "gap")})
	must(t, "flush gap", b.Flush(bg))
	wantErr(t, "gap", result(t, "gap", gap), domain.ErrStaleGen)
}

// testBatchByteBound: writes above MaxBytes split over several Txs of one
// Flush; a single larger write still goes alone.
func testBatchByteBound(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{MaxBytes: 10})
	b := st.Batcher()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	rs := []<-chan error{
		b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "12345678")}),
		b.Write(id, l, []domain.Chunk{data(3, l.Gen, 1, "12345678")}),
		b.Write(id, l, []domain.Chunk{data(4, l.Gen, 1, "this one is larger")}),
	}
	must(t, "flush", b.Flush(bg))
	for _, r := range rs {
		must(t, "write", result(t, "write", r))
	}
	if n := f.txs.Load(); n != 3 {
		t.Fatalf("%d flush Txs, want 3", n)
	}
	if got := payloadsOf(t, e, id); len(got) != 4 {
		t.Fatalf("stream %q", got)
	}
}

// testBatchBackoff: while the database fails, Run spaces its flushes out
// instead of retrying every Period; once it recovers the write lands.
func testBatchBackoff(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{Period: 5 * time.Millisecond})
	b := st.Batcher()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	f.refuse.Store(true)
	r := b.Write(id, l, []domain.Chunk{data(2, l.Gen, 1, "x")})
	ctx, cancel := context.WithCancel(bg)
	done := make(chan struct{})
	go func() { b.Run(ctx); close(done) }()
	time.Sleep(300 * time.Millisecond)
	if n := f.txs.Load(); n > 8 {
		t.Errorf("%d flush Txs in 300ms at a 5ms period: no backoff", n)
	}
	f.refuse.Store(false)
	select {
	case err := <-r:
		must(t, "write after recovery", err)
	case <-time.After(3 * time.Second):
		t.Fatal("write not flushed after recovery")
	}
	cancel()
	<-done
}
