package domain

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// wellFormed builds a stream the write rules allow from random bytes: seqs
// 1.., a GenStart first, gens that only grow, a new gen restarting at a
// round between its predecessor's start and the head's round plus one,
// Round chunks that count up, and a Seal as the last chunk when seal is set.
func wellFormed(data []byte, seal bool) []Chunk {
	var cs []Chunk
	gen, round, startRound := int64(0), 0, 0
	add := func(c Chunk) { c.Seq = int64(len(cs)) + 1; cs = append(cs, c) }
	startGen := func(b byte) {
		gen += 1 + int64(b%3)
		if startRound == 0 {
			round = 1
		} else {
			round = startRound + int(b>>2)%(round-startRound+2)
		}
		startRound = round
		add(Chunk{Gen: gen, Round: round, Kind: ChunkGenStart})
	}
	startGen(0)
	for _, b := range data {
		switch {
		case b%8 < 5:
			add(Chunk{Gen: gen, Round: round, Kind: ChunkData, Payload: []byte{b}})
		case b%8 < 7:
			round++
			add(Chunk{Gen: gen, Round: round, Kind: ChunkRound, After: kernel.NodeID(fmt.Sprint("n", len(cs)))})
		default:
			startGen(b)
		}
	}
	if seal {
		add(Chunk{Gen: gen, Round: round, Kind: ChunkSeal, Outcome: Outcome{Status: Completed}})
	}
	return cs
}

func headOf(cs []Chunk) StreamHead { return StreamHead{Next: 1}.Advance(cs) }

// readFrom follows a reader at c through Resume the way Follow does: each
// plan to read delivers every chunk from FromSeq to the tail.
func readFrom(t *testing.T, cs []Chunk, h StreamHead, c kernel.Cursor) (delivered []int64, end kernel.Cursor, mode ResumeMode) {
	t.Helper()
	for range 4 {
		// A reader whose gen was superseded at or before its offset has been
		// shown output the newer gen withdrew: it restarts at the first newer
		// gen's start. Otherwise it continues right after its cursor.
		restart := int64(0)
		for _, ch := range cs {
			if ch.Kind == ChunkGenStart && ch.Gen > c.Gen {
				restart = ch.Seq
				break
			}
		}
		usable := c.Gen >= 0 && c.Offset >= 0 && (c.Gen == 0) == (c.Offset == 0) // "gen.offset", zero only at the start
		superseded := usable && restart != 0 && restart <= c.Offset
		plan, err := Resume(c, h)
		if superseded && (err != nil || plan.Mode != ResumeRead || plan.FromSeq != restart) {
			t.Fatalf("Resume(%v) = %+v, %v; the gen started at seq %d, so the reader restarts there", c, plan, err, restart)
		}
		if err != nil {
			t.Fatalf("Resume(%v) of a cursor the reader holds: %v", c, err)
		}
		if plan.Mode != ResumeRead {
			return delivered, c, plan.Mode
		}
		for _, ch := range cs[plan.FromSeq-1:] {
			delivered = append(delivered, ch.Seq)
			c = kernel.Cursor{Gen: ch.Gen, Offset: ch.Seq}
		}
	}
	t.Fatalf("a reader at the tail of %d chunks keeps being told to read", len(cs))
	return nil, c, 0
}

// FuzzResume holds Resume to what a reader needs on any stream and any
// cursor: an unusable cursor is ErrInvalidCursor and nothing else; a plan
// never skips a chunk, and replays one only by rereading from a newer gen's
// GenStart; a reader that follows the plans ends at the tail, at the Seal
// when there is one, having been shown every chunk once from where it
// started. sel picks the cursor: the raw numbers, a spot in the stream, or
// the cursor of one of its chunks.
func FuzzResume(f *testing.F) {
	f.Add([]byte{0, 0, 7, 1, 0, 5, 7, 0}, true, uint8(0), int64(1), int64(3))
	f.Add([]byte{0, 0, 7, 1, 0, 5, 7, 0}, false, uint8(1), int64(1), int64(6))
	f.Add([]byte{0, 6, 5, 7, 0, 0}, true, uint8(2), int64(0), int64(4))
	f.Add([]byte{}, false, uint8(0), int64(-1), int64(0))
	// gen 1 read to seq 5, after gen 2 started at 4 and gen 3 at 7
	f.Add([]byte{0, 0, 15, 0, 5, 15, 0}, true, uint8(0), int64(1), int64(5))
	f.Add([]byte{0, 0, 15, 0, 5, 15, 0}, false, uint8(0), int64(2), int64(8))
	f.Add([]byte{0, 0, 15, 0, 5, 15, 0}, true, uint8(0), int64(1), int64(3))
	f.Fuzz(func(t *testing.T, data []byte, seal bool, sel uint8, g, o int64) {
		cs := wellFormed(data, seal)
		h := headOf(cs)
		c := kernel.Cursor{Gen: g, Offset: o}
		own := false // the cursor is one of the stream's own chunks
		switch sel % 3 {
		case 1:
			c = kernel.Cursor{Gen: int64(uint64(g) % uint64(h.Gen+2)), Offset: int64(uint64(o) % uint64(h.Tail+3))}
		case 2:
			if i := int(uint64(o) % uint64(h.Tail+1)); i > 0 {
				c = kernel.Cursor{Gen: cs[i-1].Gen, Offset: cs[i-1].Seq}
				own = true
			} else {
				c, own = kernel.Cursor{}, true
			}
		}
		// A reader whose gen was superseded at or before its offset has been
		// shown output the newer gen withdrew: it restarts at the first newer
		// gen's start. Otherwise it continues right after its cursor.
		restart := int64(0)
		for _, ch := range cs {
			if ch.Kind == ChunkGenStart && ch.Gen > c.Gen {
				restart = ch.Seq
				break
			}
		}
		usable := c.Gen >= 0 && c.Offset >= 0 && (c.Gen == 0) == (c.Offset == 0) // "gen.offset", zero only at the start
		superseded := usable && restart != 0 && restart <= c.Offset
		plan, err := Resume(c, h)
		if superseded && (err != nil || plan.Mode != ResumeRead || plan.FromSeq != restart) {
			t.Fatalf("Resume(%v) = %+v, %v; the gen started at seq %d, so the reader restarts there", c, plan, err, restart)
		}
		if err != nil {
			if !errors.Is(err, ErrInvalidCursor) || own {
				t.Fatalf("Resume(%v) = %v; want a cursor of the stream's own chunk to resume, and any other failure to be ErrInvalidCursor", c, err)
			}
			return
		}
		switch plan.Mode {
		case ResumeRead:
			if plan.FromSeq < 1 || plan.FromSeq > h.Tail || plan.FromSeq > c.Offset+1 {
				t.Fatalf("Resume(%v) reads from %d of %d: a chunk would be skipped or missing", c, plan.FromSeq, h.Tail)
			}
			if !superseded && plan.FromSeq != c.Offset+1 {
				t.Fatalf("Resume(%v) reads from %d, not right after the cursor", c, plan.FromSeq)
			}
		case ResumeWait:
			if h.Sealed || c.Offset < h.Tail || plan.FromSeq != c.Offset+1 {
				t.Fatalf("Resume(%v) waits on a stream with tail %d sealed %v, from %d", c, h.Tail, h.Sealed, plan.FromSeq)
			}
		case ResumeDone:
			if !h.Sealed || c.Offset != h.SealSeq || c.Offset != h.Tail {
				t.Fatalf("Resume(%v) is done on a stream with tail %d sealed %v at %d", c, h.Tail, h.Sealed, h.SealSeq)
			}
		}
		delivered, end, mode := readFrom(t, cs, h, c)
		for i := 1; i < len(delivered); i++ {
			if delivered[i] != delivered[i-1]+1 {
				t.Fatalf("reader at %v was shown %v: not consecutive", c, delivered)
			}
		}
		if c.Offset <= h.Tail && end.Offset != h.Tail {
			t.Fatalf("reader at %v ends at %v on a stream with tail %d", c, end, h.Tail)
		}
		if (mode == ResumeDone) != h.Sealed && c.Offset <= h.Tail {
			t.Fatalf("reader at %v ends %v on a stream sealed %v", c, mode, h.Sealed)
		}
		if c == (kernel.Cursor{}) && (len(delivered) != int(h.Tail) || len(delivered) > 0 && delivered[0] != 1) {
			t.Fatalf("a reader from the start was shown %v of %d chunks", delivered, h.Tail)
		}
	})
}

// FuzzFoldAndVoid: a head folded from the control chunks and the tail, as
// the data layer reads it, is the head of every chunk in turn; and the
// chunks a later gen withdraws are those a reader that drops them as each
// GenStart arrives no longer shows.
func FuzzFoldAndVoid(f *testing.F) {
	f.Add([]byte{0, 0, 5, 0, 7, 0, 0, 5, 7, 0}, true)
	f.Add([]byte{7, 7, 7, 0, 5, 7}, false)
	// the tail is a data chunk: only the tail read carries its seq
	f.Add([]byte{0, 0, 0}, false)
	f.Add([]byte{0, 5, 7, 0, 0}, false)
	f.Fuzz(func(t *testing.T, data []byte, seal bool) {
		cs := wellFormed(data, seal)
		var control []Chunk
		for _, c := range cs {
			if c.Control() {
				control = append(control, c)
			}
		}
		want := headOf(cs)
		if got := Fold(control, &cs[len(cs)-1]); !reflect.DeepEqual(got, want) {
			t.Fatalf("Fold of the control chunks and the tail:\n%+v\nwant the head of all %d chunks:\n%+v", got, len(cs), want)
		}
		var shown []int64
		for _, c := range cs {
			if c.Kind == ChunkGenStart {
				shown = slices.DeleteFunc(shown, func(seq int64) bool {
					s := cs[seq-1]
					return s.Kind != ChunkGenStart && s.Round >= c.Round
				})
			}
			shown = append(shown, c.Seq)
		}
		for _, c := range cs {
			if got, want := Voided(c, want), !slices.Contains(shown, c.Seq); got != want {
				t.Fatalf("Voided(seq %d %v gen %d round %d) = %v; a reader dropping withdrawn chunks shows it: %v", c.Seq, c.Kind, c.Gen, c.Round, got, !want)
			}
		}
	})
}
