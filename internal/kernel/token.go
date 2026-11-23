package kernel

import (
	"cmp"
	"context"
)

// Seq is a position in an append-only log. Seqs of one key start at 1 and
// have no gaps; 0 means "before the first record".
type Seq int64

// LeaseRef is the only fence token. While a lease row exists its Gen grows
// monotonically per Key and is never reused, so (Key, Gen) names one holder.
type LeaseRef struct {
	Key string
	Gen int64
}

// LeaseSource yields the current fence token of an operation. A static
// LeaseRef satisfies it directly; an in-process call that moves to the
// background may supply a live source whose generation advances across the
// handoff.
type LeaseSource interface {
	CurrentLease(ctx context.Context) (LeaseRef, error)
}

// CurrentLease returns r unchanged.
func (r LeaseRef) CurrentLease(context.Context) (LeaseRef, error) { return r, nil }

// Cursor is a stream read position: the lease generation that wrote the
// chunks and the offset within that generation.
type Cursor struct {
	Gen    int64
	Offset int64
}

// Compare orders cursors by Gen, then Offset. It returns -1, 0 or +1.
func (c Cursor) Compare(o Cursor) int {
	if c.Gen != o.Gen {
		return cmp.Compare(c.Gen, o.Gen)
	}
	return cmp.Compare(c.Offset, o.Offset)
}
