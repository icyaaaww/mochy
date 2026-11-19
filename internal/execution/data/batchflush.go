package data

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/execution/app"
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// taken is one stream's writes in a flush; parent is the stream driving an
// adopted child, nil otherwise.
type taken struct {
	id     kernel.ExecID
	st     *bstream
	ws     []bwrite
	parent *bstream
}

// Flush appends every stream's queued writes; an adopted child's only while
// its parent still holds its lease. One Tx holds at most MaxBytes of
// payload (a single larger write goes alone); what did not fit goes in the
// next Tx of the same Flush. A failed Tx puts every write back and ends the
// Flush; one the database refused for data (store.ErrRejected) is rolled back
// and its streams are written alone. A stream refused by its fence, CAS or
// data, or a child whose parent lost its lease, fails its writers and stays
// lost.
func (b *Batcher) Flush(ctx context.Context) error { return b.flush(ctx, false) }

// flush is Flush; dueOnly leaves the streams the period does not flush yet.
func (b *Batcher) flush(ctx context.Context, dueOnly bool) error {
	for {
		more, err := b.flushOnce(ctx, dueOnly)
		if err != nil || !more {
			return err
		}
	}
}

// flushOnce is one Tx; more reports writes left for a later Tx. A round
// that left a held stream queued ends the Flush so the next round does not
// take its writes again at once.
func (b *Batcher) flushOnce(ctx context.Context, dueOnly bool) (bool, error) {
	items, more := b.take(dueOnly)
	if len(items) == 0 {
		return false, nil
	}
	busy, err := b.flushItems(ctx, items)
	return more && err == nil && !busy, err
}

// flushItems writes items in one Tx and settles them. busy reports a stream
// left queued because another transaction held its lease row. A Tx the
// database refused for the data of one of several streams (store.ErrRejected)
// is rolled back and each stream written alone: the one refused is lost, the
// others commit. Any other failed Tx puts every write back.
func (b *Batcher) flushItems(ctx context.Context, items []taken) (bool, error) {
	appended, parentErr, held, err := b.write(ctx, items)
	if errors.Is(err, store.ErrRejected) {
		if len(items) > 1 {
			return b.isolate(ctx, items)
		}
		appended[0], err = err, nil // the one stream is the one refused
	}
	b.settle(items, appended, parentErr, held, err)
	if err != nil {
		return false, err
	}
	return slices.Contains(held, true), nil
}

// write appends items in one Tx and returns each stream's own verdict. busy
// marks a stream whose lease row another transaction holds: the batch read
// skipped it, so its writes stay queued for the next flush.
func (b *Batcher) write(ctx context.Context, items []taken) (appended, parentErr []error, busy []bool, err error) {
	appended = make([]error, len(items))
	parentErr = make([]error, len(items))
	busy = make([]bool, len(items))
	err = b.s.db.InTx(ctx, func(_ context.Context, tx store.Tx) error {
		clear(parentErr)
		clear(busy)
		// Every lease of the flush joins the fence set in one read that
		// skips rows another transaction holds; each is then judged again
		// in memory, so one lost stream fails alone and a held one waits.
		held, err := b.s.db.Leases().CheckBatch(tx, leasesOf(items)...)
		if err != nil {
			return err
		}
		locked := make(map[string]bool, len(held))
		for _, key := range held {
			locked[key] = true
		}
		var batch []store.AppendItem
		var at []int
		for i, it := range items {
			if it.parent != nil {
				if locked[it.parent.lease.Key] {
					busy[i] = true
					continue
				}
				if parentErr[i] = b.s.db.Leases().Check(tx, it.parent.lease); parentErr[i] != nil {
					appended[i] = parentErr[i]
					continue
				}
			}
			if locked[it.st.lease.Key] {
				busy[i] = true
				continue
			}
			if err := b.s.db.Leases().Check(tx, it.st.lease); err != nil {
				appended[i] = err
				continue
			}
			batch, at = append(batch, appendItem(it)), append(at, i)
		}
		for j, r := range b.s.db.Logs().Append(tx, streamTable, batch) {
			i := at[j]
			appended[i] = r.Err
			if errors.Is(r.Err, store.ErrSeqConflict) {
				var err error
				if appended[i], err = b.retryTail(tx, items[i]); err != nil {
					return err
				}
			}
			if appended[i] == nil {
				if err := b.s.db.Hints().Publish(tx, app.StreamTopic(items[i].id), b.s.flusher); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return appended, parentErr, busy, err
}

// isolate writes each of items alone. A stream whose own Tx fails for
// another reason, a database that is down, goes back to its queue; the
// first such error is returned so the flush backs off. busy reports a stream
// left queued because another transaction held its lease row.
func (b *Batcher) isolate(ctx context.Context, items []taken) (bool, error) {
	var first error
	busy := false
	for i := range items {
		held, err := b.flushItems(ctx, items[i:i+1])
		busy = busy || held
		if first == nil {
			first = err
		}
	}
	return busy, first
}

func appendItem(it taken) store.AppendItem {
	return store.AppendItem{Key: string(it.id), ExpectedSeq: kernel.Seq(it.ws[0].cs[0].Seq - 1), Events: eventsOf(chunksOf(it.ws))}
}

// leasesOf lists the streams' and parents' leases of a flush.
func leasesOf(items []taken) []kernel.LeaseRef {
	refs := make([]kernel.LeaseRef, 0, len(items))
	for _, it := range items {
		refs = append(refs, it.st.lease)
		if it.parent != nil {
			refs = append(refs, it.parent.lease)
		}
	}
	return refs
}

// take marks the flushable streams in flight, with dueOnly only those the
// period flushes now, after putting back the writes of cuts whose Tx ended
// without committing. It takes whole writes in seq order while they fit
// MaxBytes, and at least one; more reports writes left behind for want of
// budget.
func (b *Batcher) take(dueOnly bool) (items []taken, more bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.settleEnded()
	budget := b.o.MaxBytes
	for id, st := range b.streams {
		if st.lost != nil || len(st.queue) == 0 || st.inflight != nil || st.cut != nil || dueOnly && !b.due(st) {
			continue
		}
		n := 0
		for n < len(st.queue) && (size(st.queue[n]) <= budget || len(items) == 0 && n == 0) {
			budget -= size(st.queue[n])
			n++
		}
		more = more || n < len(st.queue)
		if n == 0 {
			continue
		}
		// A parent forgotten after its seal drives the child no more; the
		// child's own fence still guards it.
		items = append(items, taken{id: id, st: st, ws: st.queue[:n:n], parent: b.streams[st.parent]})
		st.queue, st.inflight = slices.Clone(st.queue[n:]), make(chan struct{})
	}
	return items, more
}

// size is what a write counts against MaxBytes: its payloads.
func size(w bwrite) int {
	n := 0
	for _, c := range w.cs {
		n += len(c.Payload)
	}
	return n
}

func (b *Batcher) settle(items []taken, appended, parentErr []error, busy []bool, txErr error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i, it := range items {
		close(it.st.inflight)
		it.st.inflight = nil
		switch {
		case b.streams[it.id] != it.st:
			failAll(it.ws, fmt.Errorf("%w: %s reopened", domain.ErrStaleGen, it.id))
		case txErr != nil:
			for j := range it.ws {
				it.ws[j].unsure = true
			}
			it.st.requeue(it.ws)
		case busy[i]:
			it.st.requeue(it.ws)
		case appended[i] == nil:
			failAll(it.ws, nil)
		default:
			if p := it.parent; parentErr[i] != nil {
				appended[i] = fmt.Errorf("%w: parent of %s: %w", store.ErrLeaseLost, it.id, parentErr[i])
				if p.lost == nil {
					p.lost = appended[i]
					failAll(p.queue, p.lost)
					p.queue = nil
				}
			}
			it.st.lost = lostErr(it.id, appended[i])
			failAll(it.ws, it.st.lost)
			failAll(it.st.queue, it.st.lost)
			it.st.queue = nil
		}
	}
}

// lostErr names why a stream can no longer be written: a fence loss as it
// is, a CAS loss as a stale gen (another writer moved the tail).
func lostErr(id kernel.ExecID, err error) error {
	switch {
	case errors.Is(err, store.ErrSeqConflict):
		return fmt.Errorf("%w: %s: %w", domain.ErrStaleGen, id, err)
	case errors.Is(err, store.ErrFenceMismatch):
		return fmt.Errorf("%w: %s: %w", domain.ErrFenceMismatch, id, err)
	}
	return fmt.Errorf("%s: %w", id, err)
}
