package domain

import (
	"time"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
)

// PhysicalEntry is one upcast entry read directly from a branch's physical log
// sequence range together with its committed timestamp.
type PhysicalEntry struct {
	Ref   wire.NodeRef
	Entry wire.Entry
	At    time.Time
}

// PhysicalSlice is a contiguous physical range [FromSeq, ToSeq] read from one
// branch's log, skipping structural genesis (seq 1).
type PhysicalSlice struct {
	TreeID   kernel.TreeID
	BranchID kernel.BranchID
	Head     kernel.Seq
	FromSeq  kernel.Seq
	ToSeq    kernel.Seq
	Entries  []PhysicalEntry
}

// ClampPhysicalRange normalizes [fromSeq, toSeq] against a branch's head while
// skipping structural genesis (seq 1). ok is false when the resulting range is
// empty.
func ClampPhysicalRange(fromSeq, toSeq, head kernel.Seq) (lo, hi kernel.Seq, ok bool) {
	if toSeq <= 0 || head < 2 {
		return 0, 0, false
	}
	lo = max(fromSeq, 2)
	hi = min(toSeq, head)
	if hi < lo {
		return lo, hi, false
	}
	return lo, hi, true
}
