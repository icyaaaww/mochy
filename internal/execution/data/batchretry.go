package data

import (
	"bytes"
	"errors"

	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
)

// retryTail answers an item whose head CAS lost (commits-3#38). The
// batcher and a Cut are the only writers of a stream under its lease, so a
// chunk of the item at or below the durable head that repeats what is
// stored at its own seq is the item's earlier write, committed with its ack
// lost, or cut and committed behind it: it is skipped and the rest
// appended. A head behind the item or a stored chunk with other content is
// another writer and stays a seq conflict. err is an engine error that
// fails the Tx; streamErr is this stream's own result.
func (b *Batcher) retryTail(tx store.Tx, t taken) (streamErr, err error) {
	logs := b.s.db.Logs()
	key := string(t.id)
	cs := chunksOf(t.ws)
	written, head, err := durablePrefix(tx, logs, key, cs)
	switch {
	case errors.Is(err, store.ErrSeqConflict):
		return err, nil
	case err != nil:
		return nil, err
	case written == 0:
		return store.ErrSeqConflict, nil
	case written == len(cs):
		return nil, nil // the whole item is durable; write judged its lease in this Tx
	}
	rest := store.AppendItem{Key: key, ExpectedSeq: head, Events: eventsOf(cs[written:])}
	return logs.Append(tx, streamTable, []store.AppendItem{rest})[0].Err, nil
}

// durablePrefix counts the leading chunks of cs that key's stream holds at
// or below its head in tx, and returns that head. The chunks of an item
// need not be contiguous: a Cut may have committed the writes queued
// between two of them, and those rows sit between the item's rows, so each
// chunk is found by its own seq. A stored chunk with other content, or one
// missing, is another writer's: store.ErrSeqConflict.
func durablePrefix(tx store.Tx, logs store.Logs, key string, cs []domain.Chunk) (written int, head kernel.Seq, err error) {
	head, _, err = logs.Head(tx, streamTable, key)
	if err != nil {
		return 0, 0, err
	}
	for written < len(cs) && cs[written].Seq <= int64(head) {
		written++
	}
	if written == 0 {
		return 0, head, nil
	}
	i := 0
	for r, err := range logs.Range(tx, streamTable, key, kernel.Seq(cs[0].Seq-1), kernel.Seq(cs[written-1].Seq)) {
		if err != nil {
			return 0, 0, err
		}
		if int64(r.Seq) != cs[i].Seq {
			continue // a row of a Cut between two chunks of the item
		}
		if !sameEvent(r.Event, encodeChunk(cs[i])) {
			return 0, 0, store.ErrSeqConflict
		}
		if i++; i == written {
			break
		}
	}
	if i != written {
		return 0, 0, store.ErrSeqConflict
	}
	return written, head, nil
}

// sameEvent compares the stored form, which holds a chunk's seq-free
// fields: gen, round, kind, outcome and payload.
func sameEvent(a, b store.Event) bool {
	return a.Type == b.Type && a.Ver == b.Ver && bytes.Equal(a.Data, b.Data)
}
