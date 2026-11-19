package store

import (
	"iter"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/domain"
)

// Log entries and batch items.
type (
	// Event is one opaque entry {Type, Ver, Data}; the owner encodes it.
	Event = domain.Event
	// Record is an Event read back with its Seq and write time At.
	Record = domain.Record
	// AppendItem is one stream of an Append.
	AppendItem = domain.AppendItem
	// AppendResult pairs with the AppendItem of the same index.
	AppendResult = domain.AppendResult
)

// Logs are append-only streams in owner tables. The owner's migrations
// create <table>(key, seq, type, ver, data, at) with (key, seq) unique and
// <table>_heads(key, head, fence_key) with key unique.
type Logs interface {
	// Create makes a stream bound to the immutable fenceKey (empty for an
	// unfenced stream), optionally writing evs from seq 1. An existing
	// stream returns ErrStreamExists (soft).
	Create(tx Tx, table, key, fenceKey string, evs []Event) (kernel.Seq, error)
	// Append CASes each item's heads row (head = ExpectedSeq) and judges a
	// fenced stream by the Tx's fence set (D-r3-4): a FenceKey outside it
	// is ErrFenceMismatch, a key released in the Tx ErrLeaseLost. A failed
	// item writes nothing and does not poison the Tx; the others are
	// written (D-r3-5). Results pair with items by index.
	Append(tx Tx, table string, items []AppendItem) []AppendResult
	// Head returns the head and FenceKey. A missing stream is ErrNotFound.
	Head(s Snapshot, table, key string) (head kernel.Seq, fenceKey string, err error)
	// Range reads (after, upTo] in seq order; upTo 0 reads to the end.
	Range(s Snapshot, table, key string, after, upTo kernel.Seq) iter.Seq2[Record, error]
}
