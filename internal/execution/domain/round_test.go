package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// roundStream is gen 1 opened at round 1 with one data chunk per round 1-4,
// each later round opened by OpenRound after node "a<round-1>".
func roundStream(t *testing.T) (*Execution, StreamHead, kernel.LeaseRef, []Chunk) {
	t.Helper()
	e := newRoot(t)
	h, l := opened(t, e, 1, 1)
	all := []Chunk{{Seq: 1, Gen: 1, Round: 1, Kind: ChunkGenStart}}
	for r := 1; r <= 4; r++ {
		if r > 1 {
			c, err := OpenRound(h, e.FenceKey(), l, r, kernel.NodeID("a"+string(rune('0'+r-1))))
			if err != nil {
				t.Fatalf("OpenRound(%d): %v", r, err)
			}
			h, all = h.Apply(c), append(all, c)
		}
		cs, err := Emit(h, e.FenceKey(), l, h.Round, data(1))
		if err != nil {
			t.Fatalf("Emit round %d: %v", r, err)
		}
		h, all = h.Advance(cs), append(all, cs...)
	}
	return e, h, l, all
}

func TestOpenRoundNumbersLaterChunks(t *testing.T) {
	_, h, _, all := roundStream(t)
	want := []struct {
		kind  ChunkKind
		round int
		after kernel.NodeID
	}{
		{ChunkGenStart, 1, ""}, {ChunkData, 1, ""},
		{ChunkRound, 2, "a1"}, {ChunkData, 2, ""},
		{ChunkRound, 3, "a2"}, {ChunkData, 3, ""},
		{ChunkRound, 4, "a3"}, {ChunkData, 4, ""},
	}
	if len(all) != len(want) {
		t.Fatalf("got %d chunks, want %d", len(all), len(want))
	}
	for i, w := range want {
		c := all[i]
		if c.Seq != int64(i+1) || c.Kind != w.kind || c.Round != w.round || c.After != w.after {
			t.Errorf("chunk %d = %+v, want %+v", i, c, w)
		}
	}
	if h.LastRound != (RoundMark{Seq: 7, Gen: 1, Round: 4, After: "a3"}) {
		t.Errorf("LastRound = %+v", h.LastRound)
	}
	if got := Fold(controlOf(all), &all[len(all)-1]); got.LastRound != h.LastRound || got.Round != 4 {
		t.Errorf("folded head = %+v, want LastRound %+v", got, h.LastRound)
	}
}

func TestOpenRoundRejects(t *testing.T) {
	e, h, l, _ := roundStream(t)
	_, err := OpenRound(h, e.FenceKey(), l, 3, "x")
	wantErr(t, err, ErrRoundRegress)
	_, err = OpenRound(h, e.FenceKey(), kernel.LeaseRef{Key: e.FenceKey(), Gen: 2}, 5, "x")
	wantErr(t, err, ErrNoGenStart)
	if _, err := OpenRound(h, e.FenceKey(), l, 4, "x"); err != nil {
		t.Fatalf("reopening the open round: %v", err)
	}
}

// A new gen at round 4 voids only what the older gen wrote in round 4.
func TestGenStartVoidsOnlyItsRound(t *testing.T) {
	_, h, _, all := roundStream(t)
	g := Chunk{Seq: h.Next, Gen: 2, Round: 4, Kind: ChunkGenStart}
	h = h.Apply(g)
	if h.LastRound != (RoundMark{}) {
		t.Errorf("LastRound after GenStart = %+v, want zero", h.LastRound)
	}
	for _, c := range all {
		if got, want := Voided(c, h), c.Round >= 4; got != want {
			t.Errorf("Voided(seq %d round %d %s) = %v, want %v", c.Seq, c.Round, c.Kind, got, want)
		}
	}
}

func TestCursorAt(t *testing.T) {
	_, h, _, _ := roundStream(t)
	h = h.Apply(Chunk{Seq: h.Next, Gen: 2, Round: 4, Kind: ChunkGenStart})
	h = h.Apply(Chunk{Seq: h.Next, Gen: 2, Round: 4, Kind: ChunkData})
	tests := []struct {
		seq  int64
		want kernel.Cursor
		ok   bool
	}{
		{0, kernel.Cursor{}, true},
		{1, kernel.Cursor{Gen: 1, Offset: 1}, true},
		{6, kernel.Cursor{Gen: 1, Offset: 6}, true}, // round 3 of gen 1 survives
		{7, kernel.Cursor{}, false},                 // gen 1's round 4 mark, voided
		{8, kernel.Cursor{}, false},                 // gen 1's round 4 data, voided
		{9, kernel.Cursor{Gen: 2, Offset: 9}, true}, // the GenStart
		{10, kernel.Cursor{Gen: 2, Offset: 10}, true},
		{11, kernel.Cursor{}, false}, // past the tail
		{-1, kernel.Cursor{}, false},
	}
	for _, tc := range tests {
		got, ok := h.CursorAt(tc.seq)
		if got != tc.want || ok != tc.ok {
			t.Errorf("CursorAt(%d) = (%+v, %v), want (%+v, %v)", tc.seq, got, ok, tc.want, tc.ok)
		}
	}
}

func controlOf(cs []Chunk) []Chunk {
	var out []Chunk
	for _, c := range cs {
		if c.Control() {
			out = append(out, c)
		}
	}
	return out
}
