package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// ReadReceipt is what one owner has read on one branch: a high-water mark
// of the branch seq plus a manual-unread flag (D-act-3). It is user-written
// source state, untouched by projection.
type ReadReceipt struct {
	owner        kernel.OwnerID
	branch       kernel.BranchID
	readSeq      kernel.Seq
	manualUnread bool
}

// ReceiptSnapshot is the stored form of a ReadReceipt.
type ReceiptSnapshot struct {
	Owner        kernel.OwnerID
	Branch       kernel.BranchID
	ReadSeq      kernel.Seq
	ManualUnread bool
}

// NewReadReceipt is the receipt of a branch the owner never marked.
func NewReadReceipt(o kernel.OwnerID, b kernel.BranchID) ReadReceipt {
	return ReadReceipt{owner: o, branch: b}
}

// RestoreReadReceipt rebuilds a stored receipt.
func RestoreReadReceipt(s ReceiptSnapshot) (ReadReceipt, error) {
	if s.Owner == "" || s.Branch == "" || s.ReadSeq < 0 {
		return ReadReceipt{}, fmt.Errorf("%w: receipt %+v", ErrInvalidSnapshot, s)
	}
	return ReadReceipt{owner: s.Owner, branch: s.Branch, readSeq: s.ReadSeq, manualUnread: s.ManualUnread}, nil
}

func (r ReadReceipt) Snapshot() ReceiptSnapshot {
	return ReceiptSnapshot{Owner: r.owner, Branch: r.branch, ReadSeq: r.readSeq, ManualUnread: r.manualUnread}
}

func (r ReadReceipt) Owner() kernel.OwnerID   { return r.owner }
func (r ReadReceipt) Branch() kernel.BranchID { return r.branch }
func (r ReadReceipt) ReadSeq() kernel.Seq     { return r.readSeq }
func (r ReadReceipt) ManualUnread() bool      { return r.manualUnread }

// MarkRead sets ReadSeq to max(ReadSeq, upTo) and clears ManualUnread. A
// smaller upTo is not an error. changed is false when nothing moved.
func (r ReadReceipt) MarkRead(upTo kernel.Seq) (ReadReceipt, bool) {
	next := r
	next.readSeq = max(r.readSeq, upTo)
	next.manualUnread = false
	return next, next != r
}

// Ack is an automatic receipt: it moves ReadSeq up to upTo and leaves
// ManualUnread alone, so opening an entry never clears an unread mark the
// user set (code:conversation#22).
func (r ReadReceipt) Ack(upTo kernel.Seq) (ReadReceipt, bool) {
	next := r
	next.readSeq = max(r.readSeq, upTo)
	return next, next != r
}

// MarkUnread sets ManualUnread; changed is false when it was already set.
func (r ReadReceipt) MarkUnread() (ReadReceipt, bool) {
	next := r
	next.manualUnread = true
	return next, next != r
}
