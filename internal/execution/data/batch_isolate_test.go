package data_test

import (
	"sync"
	"testing"
	"time"

	executiondata "github.com/mochyai/mochy/internal/execution/data"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/query"
)

// poisonDB refuses the rows of the streams it is told to, the way a
// database refuses a value it cannot store: the append runs a statement the
// engine rejects (a NULL key), so the Tx aborts with the engine's own
// classified error. One such stream must not stop the others from being
// written (old TestAppendEventBatchIsolatesARefusedRun; perf#68).
type poisonDB struct {
	store.DB
	mu     sync.Mutex
	poison map[string]bool
}

func (p *poisonDB) refuse(id kernel.ExecID) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.poison[string(id)] = true
}

func (p *poisonDB) refuses(items []store.AppendItem) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, it := range items {
		if p.poison[it.Key] {
			return true
		}
	}
	return false
}

func (p *poisonDB) Logs() store.Logs { return poisonLogs{p.DB.Logs(), p} }

type poisonLogs struct {
	store.Logs
	p *poisonDB
}

// Append fails every item with the engine's error, as a hard error of the
// real Append does, when one of the items is poisoned.
func (l poisonLogs) Append(tx store.Tx, table string, items []store.AppendItem) []store.AppendResult {
	if !l.p.refuses(items) {
		return l.Logs.Append(tx, table, items)
	}
	_, err := query.Of(tx).Exec(`INSERT INTO ` + table + ` (key, seq, type, ver, data, at)
		VALUES (NULL, 1, 'x', 1, NULL, ` + query.Pick(l.p.Engine(), "now()", "0") + `)`)
	res := make([]store.AppendResult, len(items))
	for i := range res {
		res[i].Err = err
	}
	return res
}

// poisonStore is a store on e's database whose appends go through a
// poisonDB.
func poisonStore(t *testing.T, e *env) (*executiondata.Store, *poisonDB) {
	t.Helper()
	p := &poisonDB{DB: e.db, poison: map[string]bool{}}
	st, err := executiondata.New(p, executiondata.BatchOptions{Period: time.Hour})
	must(t, "store", err)
	return st, p
}

// openedOn is openedStream for b, the batcher of another store on e's
// database.
func openedOn(t *testing.T, e *env, b *executiondata.Batcher) (kernel.ExecID, kernel.LeaseRef) {
	t.Helper()
	id, l := newStream(t, e)
	must(t, "gen start", appendChunks(t, e, id, 0, l, genStart(1, l.Gen, 1)))
	b.Opened(id, l, domain.KindTool)
	return id, l
}

// testBatchRefusedStreamLostAlone: the database refuses one stream's rows
// in a flush that carries three. The other two commit in the same Flush,
// the refused one's writers get the database's refusal and the stream stays
// lost, and the others keep being written.
func testBatchRefusedStreamLostAlone(t *testing.T, e *env) {
	st, p := poisonStore(t, e)
	b := st.Batcher()
	before, lb := openedOn(t, e, b)
	bad, lbad := openedOn(t, e, b)
	after, la := openedOn(t, e, b)
	p.refuse(bad)
	rBefore := b.Write(before, lb, []domain.Chunk{data(2, lb.Gen, 1, "before")})
	rBad := b.Write(bad, lbad, []domain.Chunk{data(2, lbad.Gen, 1, "bad")})
	rAfter := b.Write(after, la, []domain.Chunk{data(2, la.Gen, 1, "after")})
	must(t, "flush", b.Flush(bg))
	must(t, "stream before", result(t, "before", rBefore))
	must(t, "stream after", result(t, "after", rAfter))
	wantErr(t, "refused stream", result(t, "bad", rBad), store.ErrRejected)
	for id, want := range map[kernel.ExecID]int64{before: 2, after: 2, bad: 1} {
		if n := tail(t, e, id); n != want {
			t.Fatalf("tail of %s is %d, want %d", id, n, want)
		}
	}
	wantErr(t, "later write to the refused stream", result(t, "later", b.Write(bad, lbad, []domain.Chunk{data(3, lbad.Gen, 1, "x")})), store.ErrRejected)
	r := b.Write(before, lb, []domain.Chunk{data(3, lb.Gen, 1, "more")})
	must(t, "flush after", b.Flush(bg))
	must(t, "write after", result(t, "more", r))
}

// testBatchRefusedStreamAlone: the stream the database refuses is the only
// one in the flush; it is lost without the flush reporting a failure.
func testBatchRefusedStreamAlone(t *testing.T, e *env) {
	st, p := poisonStore(t, e)
	b := st.Batcher()
	bad, l := openedOn(t, e, b)
	p.refuse(bad)
	r := b.Write(bad, l, []domain.Chunk{data(2, l.Gen, 1, "bad")})
	must(t, "flush", b.Flush(bg))
	wantErr(t, "refused stream", result(t, "bad", r), store.ErrRejected)
}

// testBatchDownDatabaseLosesNoStream: a database that is down fails the
// flush of several streams without isolating any of them as refused; every
// write waits and lands once it is back.
func testBatchDownDatabaseLosesNoStream(t *testing.T, e *env) {
	st, f := flakyStore(t, e, executiondata.BatchOptions{})
	b := st.Batcher()
	a, la := openedOn(t, e, b)
	c, lc := openedOn(t, e, b)
	ra := b.Write(a, la, []domain.Chunk{data(2, la.Gen, 1, "a")})
	rc := b.Write(c, lc, []domain.Chunk{data(2, lc.Gen, 1, "c")})
	f.refuse.Store(true)
	if err := b.Flush(bg); err == nil {
		t.Fatal("flush on a database that is down returned nil")
	}
	pendingAnswer(t, "a", ra)
	pendingAnswer(t, "c", rc)
	f.refuse.Store(false)
	must(t, "flush after recovery", b.Flush(bg))
	must(t, "a", result(t, "a", ra))
	must(t, "c", result(t, "c", rc))
	if ta, tc := tail(t, e, a), tail(t, e, c); ta != 2 || tc != 2 {
		t.Fatalf("tails %d %d, want 2 2", ta, tc)
	}
}
