// Package stream re-encodes an execution's native AG-UI stream in the old
// frontend's protocol: RUN_STARTED with the run's metadata first, integer
// event ids, the replay_end marker of a resume, round_discard for a
// takeover, the old in-order stream closes and terminal codes.
package stream

import (
	"github.com/mochyai/mochy/internal/execution/domain"
	"github.com/mochyai/mochy/internal/kernel"
)

// GenBase splits an old event id: below it the id is a durable chunk's seq
// minus one; at or above it, gen*GenBase + seq-1 of a chunk taken from the
// LiveHub, which a crash may lose.
const GenBase = 1_000_000_000

// EventID is the old id of the chunk at seq of gen.
func EventID(c domain.Chunk, live bool) int64 {
	if live {
		return c.Gen*GenBase + c.Seq - 1
	}
	return c.Seq - 1
}

// Plan is where a stream starts. Chunks before ShowFrom re-encode silently
// from Cursor so the encoder's open streams match the original stream.
// A resumed stream reports ResumeOffset and LiveOffset (and RoundAfter for
// from=round) and writes replay_end once the chunk at LiveOffset is shown.
// Lost: the client's cursor names a chunk the run lost; the stream then
// writes RUN_STARTED with ResumeOffset past it and drops. Done: the run
// ended with nothing after the cursor.
type Plan struct {
	Cursor       kernel.Cursor
	ShowFrom     int64
	Resumed      bool
	ResumeOffset int64
	LiveOffset   int64
	RoundAfter   kernel.NodeID
	Lost         bool
	Done         bool

	// genStart and roundMark, when set, bound the gen's chunks before the
	// round mark that settle scans for the previous round's end.
	genStart, roundMark int64
}

// Fresh shows the whole stream with no resume fields.
func Fresh() Plan { return Plan{ShowFrom: 1} }

// Resume plans a reconnect at old id n, the last chunk the client applied;
// the stream resends that chunk, which the client skips.
func Resume(h domain.StreamHead, n int64) Plan {
	p := Plan{Resumed: true, ResumeOffset: n, LiveOffset: h.Tail}
	seq, ok := cursorSeq(h, n)
	if !ok {
		p.Lost, p.ResumeOffset = true, n+1
		return p
	}
	p.ShowFrom = seq + 1
	if h.Sealed && p.ShowFrom >= h.SealSeq {
		p.Done = true
		return p
	}
	// The old reconnect waited for the cursor's chunk before it took the
	// head, so the chunk it resends is always backlog.
	p.LiveOffset = max(p.LiveOffset, p.ShowFrom)
	p.Cursor = primeCursor(h, p.ShowFrom)
	return p
}

// cursorSeq is the seq the client's last chunk follows, when its id still
// names a chunk of the run: a durable id n<GenBase is the chunk at n+1,
// valid while CursorAt(n+1) is (a takeover's GenStart is, though the
// chunk before it was voided); a live id is valid while its gen's chunk
// exists. A chunk past the durable tail that the stream's current gen may
// still write is awaited, as the old reconnect did; past the tail of a
// sealed stream a durable id is Done.
func cursorSeq(h domain.StreamHead, n int64) (int64, bool) {
	if n < GenBase {
		_, ok := h.CursorAt(n + 1)
		return n, ok || n+1 > h.Tail
	}
	gen, seq := n/GenBase, n%GenBase+1
	if seq > h.Tail {
		return seq - 1, !h.Sealed && h.Gen == gen
	}
	if c, ok := h.CursorAt(seq); !ok || c.Gen != gen {
		return 0, false
	}
	return seq - 1, true
}

// ResumeRound plans from=round: the stream starts at the current round's
// mark (its GenStart before the first Round chunk) and reports the node
// committed before it. A Round mark is written at the next model call, but
// the old round began at the previous round's commit, so the tool results
// in between belong to it: Serve moves ShowFrom back to them (settle).
func ResumeRound(h domain.StreamHead) Plan {
	mark := roundStart(h, h.Tail+1)
	p := Plan{Resumed: true, ShowFrom: mark, ResumeOffset: mark - 1, LiveOffset: h.Tail}
	if h.Sealed && mark >= h.SealSeq {
		p.Done = true
		return p
	}
	p.Cursor = primeCursor(h, mark)
	if h.LastRound.Seq == mark {
		p.RoundAfter = h.LastRound.After
		if g := genStartBefore(h, mark); g < mark {
			p.Cursor, p.genStart, p.roundMark = primeCursor(h, g), g, mark
		}
	}
	return p
}

// genStartBefore is the seq of the latest GenStart before seq, else 1.
func genStartBefore(h domain.StreamHead, seq int64) int64 {
	start := int64(1)
	for _, g := range h.GenStarts {
		if g.Seq < seq {
			start = g.Seq
		}
	}
	return start
}

// roundStart is the seq of the last round mark at or before seq: the head's
// Round chunk, else the latest GenStart, else the first chunk.
func roundStart(h domain.StreamHead, seq int64) int64 {
	if h.LastRound.Seq > 0 && h.LastRound.Seq <= seq {
		return h.LastRound.Seq
	}
	start := int64(1)
	for _, g := range h.GenStarts {
		if g.Seq <= seq {
			start = g.Seq
		}
	}
	return start
}

// primeCursor is the Follow cursor that reads from the round mark at or
// before show, or from the start when the chunk before it is gone.
func primeCursor(h domain.StreamHead, show int64) kernel.Cursor {
	c, ok := h.CursorAt(roundStart(h, show) - 1)
	if !ok {
		return kernel.Cursor{}
	}
	return c
}
