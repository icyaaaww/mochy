package domain

import (
	"fmt"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

// AttemptRecord is the end record of one attempt. LeaseGen with the item's
// FenceKey restores the attempt's LeaseRef.
type AttemptRecord struct {
	No        AttemptNo
	LeaseGen  int64
	Holder    HolderID
	StartedAt time.Time
	EndedAt   time.Time
	Outcome   Outcome
}

// NewAttemptRecord builds the record of the attempt a that ev ended. Take a
// from Item.Attempt before calling End or TakeOver.
func NewAttemptRecord(a Attempt, ev AttemptEnded) AttemptRecord {
	return AttemptRecord{
		No: ev.No, LeaseGen: ev.Lease.Gen, Holder: a.Holder,
		StartedAt: a.StartedAt, EndedAt: ev.EndedAt, Outcome: ev.Outcome,
	}
}

// ExpectedSeq is the log position the record is appended after: seq of the
// stream equals AttemptNo, so the record of No goes after No-1.
func (r AttemptRecord) ExpectedSeq() kernel.Seq { return kernel.Seq(r.No - 1) }

// AttemptLog is the attempt history of one item: exactly one end record per
// AttemptNo, contiguous from 1. It is appended in the Tx that changes the
// item, guarded by the item's version CAS, and purged with it.
type AttemptLog struct {
	item ItemID
	recs []AttemptRecord
}

// FoldAttemptLog rebuilds the log of item from its records in seq order.
func FoldAttemptLog(item ItemID, recs []AttemptRecord) (*AttemptLog, error) {
	l := &AttemptLog{item: item}
	for _, r := range recs {
		if err := l.AppendEnded(r); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// AppendEnded adds the next record; its No must follow the last one.
func (l *AttemptLog) AppendEnded(r AttemptRecord) error {
	if want := AttemptNo(len(l.recs) + 1); r.No != want {
		return fmt.Errorf("%w: item %s record %d, want %d", ErrStaleAttempt, l.item, r.No, want)
	}
	l.recs = append(l.recs, r)
	return nil
}

// Item is the item the log belongs to.
func (l *AttemptLog) Item() ItemID { return l.item }

// Records returns a copy of the records, for diagnostics only.
func (l *AttemptLog) Records() []AttemptRecord { return append([]AttemptRecord(nil), l.recs...) }
