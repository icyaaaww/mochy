package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// ResumeMode says what a reader at a cursor does next.
type ResumeMode int

const (
	// ResumeRead reads durable chunks from FromSeq on.
	ResumeRead ResumeMode = iota + 1
	// ResumeWait waits for the stream to grow, then resolves again.
	ResumeWait
	// ResumeDone: the reader has read the Seal.
	ResumeDone
)

// ResumePlan is the result of Resume.
type ResumePlan struct {
	Mode    ResumeMode
	FromSeq int64
}

// Resume decides where a reader at cursor c (the gen and seq of the last
// chunk it saw; zero before the first) continues. When a later gen started
// at or before c.Offset, the reader rereads from that GenStart, which it
// renders as a reset. A reader at or past the durable tail waits: an
// in-process reader may be ahead of the tail.
func Resume(c kernel.Cursor, h StreamHead) (ResumePlan, error) {
	if c.Gen < 0 || c.Offset < 0 || (c.Offset == 0) != (c.Gen == 0) {
		return ResumePlan{}, fmt.Errorf("%w: %d.%d", ErrInvalidCursor, c.Gen, c.Offset)
	}
	for _, g := range h.GenStarts {
		if g.Gen > c.Gen {
			if g.Seq <= c.Offset {
				return ResumePlan{Mode: ResumeRead, FromSeq: g.Seq}, nil
			}
			break
		}
	}
	switch {
	case h.Sealed && c.Offset >= h.SealSeq:
		if c.Offset > h.SealSeq || genAt(h, c.Offset) != c.Gen {
			return ResumePlan{}, fmt.Errorf("%w: %d.%d past seal", ErrInvalidCursor, c.Gen, c.Offset)
		}
		return ResumePlan{Mode: ResumeDone}, nil
	case c.Offset >= h.Tail:
		return ResumePlan{Mode: ResumeWait, FromSeq: c.Offset + 1}, nil
	case c.Offset > 0 && genAt(h, c.Offset) != c.Gen:
		return ResumePlan{}, fmt.Errorf("%w: seq %d is not gen %d", ErrInvalidCursor, c.Offset, c.Gen)
	}
	return ResumePlan{Mode: ResumeRead, FromSeq: c.Offset + 1}, nil
}

// genAt is the gen that wrote seq: that of the last GenStart at or before it.
func genAt(h StreamHead, seq int64) int64 {
	var gen int64
	for _, g := range h.GenStarts {
		if g.Seq > seq {
			break
		}
		gen = g.Gen
	}
	return gen
}
