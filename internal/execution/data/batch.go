package data

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// BatchOptions: Period is the flush interval (default 50ms). MaxBytes
// bounds the payload bytes of one flush Tx (default 1 MiB, old
// eventWriteBytes). RunsAtCut, which the deployment plan sets where one
// process is on the store (hostdomain.FlushAtCut), leaves a run stream's
// chunks to its cut instead of every period, unless its queue holds half
// the LiveHub's window or MaxBytes: every reader is in this process and
// reads them from the LiveHub.
type BatchOptions struct {
	Period    time.Duration
	MaxBytes  int
	RunsAtCut bool
}

// Batcher is the process's one write path of registered streams: every
// Period it appends all queued chunks in one Append Tx. Keys are not
// renewed (D-r2-1); an adopted child's append checks its parent's lease in
// the same Tx, so a child stops with the parent that drives it.
type Batcher struct {
	s *Store
	o BatchOptions

	mu      sync.Mutex
	streams map[kernel.ExecID]*bstream
	cuts    map[*bcut]bool // cuts whose Tx has not been settled
}

var _ app.StreamBatcher = (*Batcher)(nil)

// bstream is one registered stream. inflight (open while a flush holds
// its writes, closed when it settles) and cut are exclusive: a flush never
// takes writes behind a cut, and a cut takes only writes not in flight, so
// the queue always continues the durable tail.
type bstream struct {
	lease    kernel.LeaseRef
	atCut    bool // flushed by the period only past the early threshold
	queue    []bwrite
	inflight chan struct{}
	cut      *bcut // the writes a caller's Tx holds
	lost     error // sticky: why later writes fail

	parent kernel.ExecID // set on an adopted child
}

// bwrite is one Write. unsure: a flush Tx failed and put it back in the
// queue, though that Tx may have committed with its ack lost; the next Cut
// judges it against the durable tail before it hands it out.
type bwrite struct {
	cs     []domain.Chunk
	res    chan error
	unsure bool
}

// chunksOf is the chunks of ws in order.
func chunksOf(ws []bwrite) []domain.Chunk {
	var cs []domain.Chunk
	for _, w := range ws {
		cs = append(cs, w.cs...)
	}
	return cs
}

// bcut is one Cut: ws went into tx, and settle once, by tx's OnCommit or
// by the first Cut or flush that finds tx done without it.
type bcut struct {
	id kernel.ExecID
	st *bstream
	ws []bwrite
	tx store.Tx
}

func newBatcher(s *Store, o BatchOptions) *Batcher {
	if o.Period <= 0 {
		o.Period = 50 * time.Millisecond
	}
	if o.MaxBytes <= 0 {
		o.MaxBytes = 1 << 20
	}
	return &Batcher{s: s, o: o, streams: map[kernel.ExecID]*bstream{}, cuts: map[*bcut]bool{}}
}

func (b *Batcher) Write(id kernel.ExecID, lease kernel.LeaseRef, cs []domain.Chunk) <-chan error {
	res := make(chan error, 1)
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.streams[id]
	switch {
	case len(cs) == 0:
		res <- nil
	case st == nil || st.lease.Gen < lease.Gen || st.lease.Key != lease.Key:
		res <- fmt.Errorf("%w: %s gen %d", domain.ErrNoGenStart, id, lease.Gen)
	case st.lease.Gen > lease.Gen:
		res <- fmt.Errorf("%w: %s gen %d behind %d", domain.ErrStaleGen, id, lease.Gen, st.lease.Gen)
	case st.lost != nil:
		res <- st.lost
	default:
		st.queue = append(st.queue, bwrite{cs: cs, res: res})
	}
	return res
}

// Opened registers gen lease.Gen of id, a stream of kind k, after its
// GenStart committed. An older gen's queued writes fail as stale.
func (b *Batcher) Opened(id kernel.ExecID, lease kernel.LeaseRef, k domain.Kind) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st := b.streams[id]; st != nil {
		if st.lease == lease {
			return
		}
		failAll(st.queue, fmt.Errorf("%w: %s reopened at gen %d", domain.ErrStaleGen, id, lease.Gen))
	}
	b.streams[id] = &bstream{lease: lease, atCut: b.o.RunsAtCut && k == domain.KindRun}
}

// early is the queue size at which a stream left to its cut is flushed
// anyway: half the LiveHub's window, so the batcher catches up before the
// window would have to grow, or one flush Tx's byte budget.
const early = app.LiveWindow / 2

// due reports whether the period flushes st now. Caller holds b.mu.
func (b *Batcher) due(st *bstream) bool {
	if !st.atCut {
		return true
	}
	chunks, bytes := 0, 0
	for _, w := range st.queue {
		chunks, bytes = chunks+len(w.cs), bytes+size(w)
	}
	return chunks >= early || bytes >= b.o.MaxBytes
}

// Adopt records that parent's stream drives child: the child's appends
// then need the parent's lease too.
func (b *Batcher) Adopt(parent, child kernel.ExecID, lease kernel.LeaseRef) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st := b.streams[child]; st != nil && st.lease == lease {
		st.parent = parent
	}
}

// Forget drops id once its Seal committed; leftover writes fail sealed.
func (b *Batcher) Forget(id kernel.ExecID) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st := b.streams[id]; st != nil {
		failAll(st.queue, domain.ErrStreamSealed)
		delete(b.streams, id)
	}
}

func failAll(ws []bwrite, err error) {
	for _, w := range ws {
		w.res <- err
	}
}

// requeue puts ws back ahead of the stream's later writes, ordered by seq:
// a cut and a flush may hand theirs back in either order.
func (st *bstream) requeue(ws []bwrite) {
	st.queue = append(ws, st.queue...)
	slices.SortStableFunc(st.queue, func(a, b bwrite) int { return cmp.Compare(a.cs[0].Seq, b.cs[0].Seq) })
}

// Cut hands id's queued writes to tx. It never waits for a flush in
// flight, because tx may hold the locks that flush needs; the head CAS
// orders them, and the caller reruns the loser. A Cut while another Tx's
// cut is open is refused the same way (app.ErrCutOutstanding): its caller
// reruns once Settled returns. tx's commit acknowledges the writes; a tx
// that ends without commit puts them back, settled by the next Cut or
// flush, so a redo of the Tx cuts the same writes again. After a failed
// flush the queue may already be durable, written by a Tx whose ack was
// lost: those leading writes are acknowledged here, not handed out, and a
// durable row with other content at a queued seq is another writer's
// (store.ErrSeqConflict), as for a flush.
func (b *Batcher) Cut(tx store.Tx, id kernel.ExecID) ([]domain.Chunk, int64, error) {
	c, err := b.takeCut(tx, id)
	if c == nil {
		return nil, 0, err
	}
	cs := chunksOf(c.ws)
	if slices.ContainsFunc(c.ws, func(w bwrite) bool { return w.unsure }) {
		if cs, err = b.dropDurable(tx, c, cs); err != nil || len(cs) == 0 {
			return nil, 0, err
		}
	}
	return cs, cs[0].Seq - 1, nil
}

// takeCut moves id's queue into a cut of tx; nil with no error when there
// is none.
func (b *Batcher) takeCut(tx store.Tx, id kernel.ExecID) (*bcut, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.settleEnded()
	st := b.streams[id]
	switch {
	case st == nil:
		return nil, nil
	case st.lost != nil:
		return nil, st.lost
	case st.cut != nil:
		return nil, fmt.Errorf("%w: %s", app.ErrCutOutstanding, id)
	case len(st.queue) == 0:
		return nil, nil
	}
	c := &bcut{id: id, st: st, ws: st.queue, tx: tx}
	st.queue, st.cut, b.cuts[c] = nil, c, true
	tx.OnCommit(func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.endCut(c, true)
	})
	return c, nil
}

// dropDurable acknowledges the leading writes of c that the stream already
// holds, read in tx, and returns the chunks behind them, which the caller
// appends. A cut with nothing left, or one whose read failed, is over.
func (b *Batcher) dropDurable(tx store.Tx, c *bcut, cs []domain.Chunk) ([]domain.Chunk, error) {
	written, _, err := durablePrefix(tx, b.s.db.Logs(), string(c.id), cs)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err != nil {
		b.endCut(c, false)
		return nil, err
	}
	n, covered := 0, 0
	for n < len(c.ws) && covered+len(c.ws[n].cs) <= written {
		covered += len(c.ws[n].cs)
		n++
	}
	failAll(c.ws[:n], nil)
	if c.ws = c.ws[n:]; len(c.ws) == 0 {
		b.endCut(c, true)
	}
	return cs[written:], nil
}

// settleEnded puts back the writes of every cut whose Tx ended without
// committing. Done closes only after the OnCommit callbacks of a commit,
// so a cut still here with its Tx done did not commit. Caller holds b.mu.
func (b *Batcher) settleEnded() {
	for c := range b.cuts {
		select {
		case <-c.tx.Done():
			b.endCut(c, false)
		default:
		}
	}
}

// endCut settles c once: committed acknowledges its writes; otherwise
// they go back to the stream's queue, or fail when the stream was
// reopened or lost meanwhile. Caller holds b.mu.
func (b *Batcher) endCut(c *bcut, committed bool) {
	if !b.cuts[c] {
		return
	}
	delete(b.cuts, c)
	if c.st.cut == c {
		c.st.cut = nil
	}
	switch {
	case committed:
		failAll(c.ws, nil)
	case b.streams[c.id] != c.st:
		failAll(c.ws, fmt.Errorf("%w: %s reopened", domain.ErrStaleGen, c.id))
	case c.st.lost != nil:
		failAll(c.ws, c.st.lost)
	default:
		c.st.requeue(c.ws)
	}
}

// Settled returns once every flush in flight at the call has settled and
// every Tx holding a cut has ended, or with ctx's error. A Tx that lost the
// stream CAS to this process's own flush, or was refused by another Tx's
// cut (ErrCutOutstanding), waits here, outside any Tx, before it retries:
// on SQLite the flush needs the one write connection that an immediate retry
// would take again, and a retry that did not wait would meet the same cut.
func (b *Batcher) Settled(ctx context.Context) error {
	b.mu.Lock()
	var waits []<-chan struct{}
	for _, st := range b.streams {
		if st.inflight != nil {
			waits = append(waits, st.inflight)
		}
	}
	for c := range b.cuts {
		waits = append(waits, c.tx.Done())
	}
	b.mu.Unlock()
	for _, w := range waits {
		select {
		case <-w:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Run flushes the due streams every Period until ctx ends, then every
// stream once more and returns that final flush error. After a failed
// flush it waits longer, doubling from 50ms up to a second (old
// eventWriter), so a database in trouble is not retried every Period.
func (b *Batcher) Run(ctx context.Context) error {
	t := time.NewTimer(b.o.Period)
	defer t.Stop()
	var backoff time.Duration
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			err := b.Flush(fctx)
			cancel()
			return err
		case <-t.C:
			backoff = nextBackoff(backoff, b.flush(ctx, true))
			t.Reset(max(b.o.Period, backoff))
		}
	}
}

// nextBackoff is the wait after a flush that ended with err.
func nextBackoff(prev time.Duration, err error) time.Duration {
	if err == nil {
		return 0
	}
	return min(max(2*prev, 50*time.Millisecond), time.Second)
}
