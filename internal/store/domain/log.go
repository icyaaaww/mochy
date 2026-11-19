package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// Event is one opaque Log entry; encoding and upcasting belong to the owner.
// At is the time the entry records; zero takes the DB time of the write.
type Event struct {
	Type string
	Ver  int
	Data []byte
	At   time.Time
}

// Record is an Event read back with its seq and its time: Event.At as
// written, else the DB time it was written.
type Record struct {
	Event
	Seq kernel.Seq
	At  time.Time
}

// AppendItem is one stream of an Append.
type AppendItem struct {
	Key         string
	ExpectedSeq kernel.Seq
	Events      []Event
}

// AppendResult pairs with the AppendItem of the same index.
type AppendResult struct {
	Head kernel.Seq
	Err  error
}

// StreamState is a heads row. FenceKey is bound at Create and never changes;
// empty means an unfenced stream.
type StreamState struct {
	Key      string
	Head     kernel.Seq
	FenceKey string
}

// Advance is a head CAS: move Key from From to To.
type Advance struct {
	Key  string
	From kernel.Seq
	To   kernel.Seq
}

// KeyedEvent is one row to insert into a log table.
type KeyedEvent struct {
	Key string
	Seq kernel.Seq
	Event
}

// Number gives evs the seqs after head, in order.
func Number(key string, head kernel.Seq, evs []Event) []KeyedEvent {
	rows := make([]KeyedEvent, len(evs))
	for i, ev := range evs {
		rows[i] = KeyedEvent{Key: key, Seq: head + kernel.Seq(i+1), Event: ev}
	}
	return rows
}

// CreateStream returns the heads row and entries of a new stream holding
// evs as seq 1..n. Mutual exclusion comes from the heads row being unique:
// when it already exists the caller reports ErrStreamExists.
func CreateStream(key, fenceKey string, evs []Event) (StreamState, []KeyedEvent) {
	head := kernel.Seq(len(evs))
	return StreamState{Key: key, Head: head, FenceKey: fenceKey}, Number(key, 0, evs)
}

// PlanAppend checks the seq rule for one stream: at least one event and
// expectedSeq equal to the head, never more and never less. A nil stream
// is ErrNotFound.
func PlanAppend(s *StreamState, expectedSeq kernel.Seq, evs []Event) (Advance, error) {
	if len(evs) == 0 {
		return Advance{}, ErrEmptyAppend
	}
	if s == nil {
		return Advance{}, ErrNotFound
	}
	if expectedSeq != s.Head {
		return Advance{}, ErrSeqConflict
	}
	return Advance{Key: s.Key, From: s.Head, To: s.Head + kernel.Seq(len(evs))}, nil
}

// CheckFence is the only fence rule of an append (D-r3-4). An unfenced
// stream takes any Tx. A fenced stream needs its FenceKey in the Tx's
// fence set, whose rows were checked or written in this Tx and are held
// FOR SHARE until commit; lease is that row, nil when the key is not in
// the set. A key released in the Tx no longer guards a write.
func CheckFence(s StreamState, lease *Lease) error {
	if s.FenceKey == "" {
		return nil
	}
	if lease == nil {
		return ErrFenceMismatch
	}
	if !lease.held() {
		return ErrLeaseLost
	}
	return nil
}

// Batch is the accepted part of an Append: the head CASes and rows to
// write. Results already holds the rejected items' errors; an accepted
// item's Head is its head after the write.
type Batch struct {
	Advances []Advance
	Rows     []KeyedEvent
	Results  []AppendResult
}

// SplitBatch checks every stream on its own: emptiness, existence, fence,
// then seq. A failed stream writes nothing and does not affect the others.
// A key repeated within one batch fails from its second occurrence with
// ErrSeqConflict, since one head CAS per stream is all a batch writes.
// fences is the Tx's fence set by key.
func SplitBatch(streams map[string]StreamState, fences map[string]*Lease, items []AppendItem) Batch {
	b := Batch{Results: make([]AppendResult, len(items))}
	seen := make(map[string]bool, len(items))
	for i, it := range items {
		adv, err := splitOne(streams, fences, it)
		if err == nil && seen[it.Key] {
			err = ErrSeqConflict
		}
		if err != nil {
			b.Results[i] = AppendResult{Err: err}
			continue
		}
		seen[it.Key] = true
		b.Advances = append(b.Advances, adv)
		b.Rows = append(b.Rows, Number(it.Key, adv.From, it.Events)...)
		b.Results[i] = AppendResult{Head: adv.To}
	}
	return b
}

func splitOne(streams map[string]StreamState, fences map[string]*Lease, it AppendItem) (Advance, error) {
	if len(it.Events) == 0 {
		return Advance{}, ErrEmptyAppend
	}
	s, ok := streams[it.Key]
	if !ok {
		return Advance{}, ErrNotFound
	}
	if err := CheckFence(s, fences[s.FenceKey]); err != nil {
		return Advance{}, err
	}
	return PlanAppend(&s, it.ExpectedSeq, it.Events)
}
