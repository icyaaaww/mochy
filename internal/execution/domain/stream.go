package domain

import (
	"encoding/json"
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/runevent"
)

// ChunkKind is one of the chunk kinds the domain knows.
type ChunkKind string

const (
	ChunkGenStart ChunkKind = "gen_start"
	ChunkData     ChunkKind = "data"
	// ChunkRound opens a round within a gen: later chunks of the gen carry
	// its round, so a new gen voids only the rounds it restarts.
	ChunkRound ChunkKind = "round"
	ChunkSeal  ChunkKind = "seal"
)

// Chunk is one entry of an execution stream. Payload is opaque; Outcome
// is set on Seal; After, on a Round chunk, is the last node committed
// before the round; Kept, on a GenStart, is the node that holds the output
// the gen replaced, which readers show as kept instead of reset.
type Chunk struct {
	Seq     int64
	Gen     int64
	Round   int
	Kind    ChunkKind
	Payload []byte
	Outcome Outcome
	After   kernel.NodeID
	Kept    kernel.NodeID
}

// Control reports whether c is a control chunk: everything but Data. The
// data layer reads control chunks plus the tail to Fold a head.
func (c Chunk) Control() bool { return c.Kind != ChunkData }

// GenMark is the position of one GenStart.
type GenMark struct {
	Seq   int64
	Gen   int64
	Round int
}

// RoundMark is the position of one Round chunk.
type RoundMark struct {
	Seq   int64
	Gen   int64
	Round int
	After kernel.NodeID
}

// StreamHead is the folded state of a stream. Gen and Round are those of
// the latest chunk; Tail is its seq (0 when empty) and Next is Tail+1.
// LastRound is the latest Round chunk of the current gen, zero before its
// first.
type StreamHead struct {
	Gen       int64
	Next      int64
	Tail      int64
	Round     int
	GenStarts []GenMark
	LastRound RoundMark
	Sealed    bool
	SealSeq   int64

	rounds []GenMark // every GenStart and Round chunk, for roundAt
}

// Fold reduces the control chunks and the last chunk of a stream, in seq
// order, to its head. tail may also appear in control.
func Fold(control []Chunk, tail *Chunk) StreamHead {
	h := StreamHead{Next: 1}
	for _, c := range control {
		h = h.Apply(c)
	}
	if tail != nil && tail.Seq > h.Tail {
		h = h.Apply(*tail)
	}
	return h
}

// Apply advances h past c, which must be the next chunk.
func (h StreamHead) Apply(c Chunk) StreamHead {
	h.Tail, h.Next, h.Gen, h.Round = c.Seq, c.Seq+1, c.Gen, c.Round
	switch c.Kind {
	case ChunkGenStart:
		h.GenStarts = append(h.GenStarts[:len(h.GenStarts):len(h.GenStarts)], GenMark{c.Seq, c.Gen, c.Round})
		h.rounds = append(h.rounds[:len(h.rounds):len(h.rounds)], GenMark{c.Seq, c.Gen, c.Round})
		h.LastRound = RoundMark{}
	case ChunkRound:
		h.rounds = append(h.rounds[:len(h.rounds):len(h.rounds)], GenMark{c.Seq, c.Gen, c.Round})
		h.LastRound = RoundMark{Seq: c.Seq, Gen: c.Gen, Round: c.Round, After: c.After}
	case ChunkSeal:
		h.Sealed, h.SealSeq = true, c.Seq
	}
	return h
}

// Advance applies cs in order.
func (h StreamHead) Advance(cs []Chunk) StreamHead {
	for _, c := range cs {
		h = h.Apply(c)
	}
	return h
}

// HasGenStart reports whether gen has a GenStart in h.
func (h StreamHead) HasGenStart(gen int64) bool {
	n := len(h.GenStarts)
	return n > 0 && h.GenStarts[n-1].Gen == gen
}

// Voided reports whether c is voided in a stream with head h: a later
// GenStart of a higher gen restarted at or below c's round. GenStart and
// Seal are never voided.
func Voided(c Chunk, h StreamHead) bool {
	if c.Kind == ChunkGenStart || c.Kind == ChunkSeal {
		return false
	}
	for _, g := range h.GenStarts {
		if g.Seq > c.Seq && g.Gen > c.Gen && g.Round <= c.Round {
			return true
		}
	}
	return false
}

// CursorAt is the cursor of the chunk at seq: ok is false when seq is
// negative, past the tail, or voided by a later gen. Seq 0 is the start.
func (h StreamHead) CursorAt(seq int64) (kernel.Cursor, bool) {
	switch {
	case seq == 0:
		return kernel.Cursor{}, true
	case seq < 0 || seq > h.Tail:
		return kernel.Cursor{}, false
	}
	gen := genAt(h, seq)
	kind := ChunkData
	if h.Sealed && seq == h.SealSeq {
		kind = ChunkSeal
	}
	for _, g := range h.GenStarts {
		if g.Seq == seq {
			kind = ChunkGenStart
		}
	}
	if Voided(Chunk{Seq: seq, Gen: gen, Round: roundAt(h, seq), Kind: kind}, h) {
		return kernel.Cursor{}, false
	}
	return kernel.Cursor{Gen: gen, Offset: seq}, true
}

// roundAt is the round chunks at seq carry: that of the last GenStart or
// Round chunk at or before it.
func roundAt(h StreamHead, seq int64) int {
	var round int
	for _, m := range h.rounds {
		if m.Seq > seq {
			break
		}
		round = m.Round
	}
	return round
}

func checkFence(h StreamHead, fenceKey string, lease kernel.LeaseRef) error {
	switch {
	case lease.Key != fenceKey:
		return fmt.Errorf("%w: lease %q, stream %q", ErrFenceMismatch, lease.Key, fenceKey)
	case h.Sealed:
		return ErrStreamSealed
	}
	return nil
}

// AdvanceRounds advances the count n of completed model rounds observed on a
// run stream by chunk c. A round mark proves every earlier round committed; a
// closing text or tool-call event ends its own round. The count never
// decreases across resets or replays.
func AdvanceRounds(n int, c Chunk) int {
	switch c.Kind {
	case ChunkGenStart, ChunkRound:
		return max(n, c.Round-1)
	case ChunkData:
		var ev struct {
			Type runevent.EventType `json:"type"`
			Name string             `json:"name"`
		}
		if json.Unmarshal(c.Payload, &ev) == nil && (ev.Type == runevent.TextMessageEnd || ev.Type == runevent.ToolCallEnd ||
			ev.Type == runevent.Custom && ev.Name == runevent.RoundRemnantName) {
			return max(n, c.Round)
		}
	}
	return n
}

// RoundStart is the seq of the latest round mark at or before seq: the head's
// LastRound, else the latest GenStart, else 1.
func (h StreamHead) RoundStart(seq int64) int64 {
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

// PrimeCursor is the Follow cursor before the round mark at or before show, or
// the zero cursor when that preceding chunk is absent or voided.
func (h StreamHead) PrimeCursor(show int64) kernel.Cursor {
	c, ok := h.CursorAt(h.RoundStart(show) - 1)
	if !ok {
		return kernel.Cursor{}
	}
	return c
}

// RoundCursor is the Follow cursor before the head's latest round mark, where
// round counting starts.
func (h StreamHead) RoundCursor() kernel.Cursor { return h.PrimeCursor(h.Tail + 1) }

// HasDataBefore reports whether h holds at least one non-control chunk strictly
// before seq. Requires h to have been folded from every control chunk.
func (h StreamHead) HasDataBefore(seq int64) bool {
	if seq <= 1 {
		return false
	}
	var ctrl int64
	for _, m := range h.rounds {
		if m.Seq < seq {
			ctrl++
		}
	}
	return seq-1 > ctrl
}
