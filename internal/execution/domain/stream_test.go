package domain

import (
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

func data(n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = []byte{byte('a' + i)}
	}
	return out
}

func TestWriteRequiresGenStart(t *testing.T) {
	e := newTool(t, "t1", newRoot(t))
	key := e.FenceKey()
	h, l := opened(t, e, 1, 0)
	tests := []struct {
		name  string
		h     StreamHead
		lease kernel.LeaseRef
		want  error
	}{
		{"empty stream", Fold(nil, nil), kernel.LeaseRef{Key: key, Gen: 1}, ErrNoGenStart},
		{"newer gen not opened", h, kernel.LeaseRef{Key: key, Gen: 2}, ErrNoGenStart},
		{"zombie gen", h.Apply(Chunk{Seq: 2, Gen: 3, Round: 2, Kind: ChunkGenStart}), l, ErrStaleGen},
		{"other key", h, kernel.LeaseRef{Key: "exec:other", Gen: 1}, ErrFenceMismatch},
		{"holder", h, l, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Emit(tc.h, key, tc.lease, tc.h.Round, data(2))
			wantErr(t, err, tc.want)
		})
	}
}

func TestEmitNumbersAndRounds(t *testing.T) {
	e := newTool(t, "t1", newRoot(t))
	h, l := opened(t, e, 1, 3)
	cs, err := Emit(h, e.FenceKey(), l, 3, data(3))
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range cs {
		if c.Seq != int64(2+i) || c.Gen != 1 || c.Round != 3 || c.Kind != ChunkData {
			t.Fatalf("chunk %d = %+v", i, c)
		}
	}
	h = h.Advance(cs)
	if h.Next != 5 || h.Tail != 4 {
		t.Fatalf("head = %+v", h)
	}
	_, err = Emit(h, e.FenceKey(), l, 2, data(1))
	wantErr(t, err, ErrRoundRegress)
	s, _ := Seal(h, e.FenceKey(), l, Outcome{Status: Completed})
	_, err = Emit(h.Apply(s), e.FenceKey(), l, 3, data(1))
	wantErr(t, err, ErrStreamSealed)
}

func TestAttemptRound(t *testing.T) {
	h := Fold([]Chunk{{Seq: 1, Gen: 1, Round: 3, Kind: ChunkGenStart}}, &Chunk{Seq: 5, Gen: 1, Round: 4, Kind: ChunkData})
	tests := []struct {
		round, want int
		err         error
	}{
		{0, 5, nil}, // continue after the head's round
		{4, 4, nil}, // restart the uncommitted round 4
		{3, 3, nil}, // the GenStart's own round was never proven committed
		{2, 0, ErrRoundRegress},
		{-1, 0, ErrRoundRegress},
	}
	for _, tc := range tests {
		got, err := AttemptRound(h, tc.round)
		wantErr(t, err, tc.err)
		if got != tc.want {
			t.Fatalf("AttemptRound(%d) = %d, want %d", tc.round, got, tc.want)
		}
	}
}

func TestVoidingRule(t *testing.T) {
	e := newTool(t, "t1", newRoot(t))
	h, l1 := opened(t, e, 1, 1)
	r1, _ := Emit(h, e.FenceKey(), l1, 1, data(1)) // seq 2, round 1
	h = h.Advance(r1)
	r2, _ := Emit(h, e.FenceKey(), l1, 2, data(1)) // seq 3, round 2
	h = h.Advance(r2)
	g, err := BeginAttempt(e, h, kernel.LeaseRef{Key: e.FenceKey(), Gen: 2}, 2)
	if err != nil {
		t.Fatal(err)
	}
	h = h.Apply(g)
	if Voided(r1[0], h) || !Voided(r2[0], h) || Voided(g, h) {
		t.Fatalf("voided: round1 %v round2 %v genstart %v", Voided(r1[0], h), Voided(r2[0], h), Voided(g, h))
	}
	if h.Round != 2 || h.Gen != 2 {
		t.Fatalf("head after reset = %+v", h)
	}
	_, err = BeginAttempt(e, h, kernel.LeaseRef{Key: e.FenceKey(), Gen: 2}, 0)
	wantErr(t, err, ErrStaleGen)
}

func TestBeginAttemptOnStoppingLeavesClosingToCaller(t *testing.T) {
	e := newTool(t, "t1", newRoot(t))
	e.RequestCancel(ParentCascade, time.Time{})
	lease := kernel.LeaseRef{Key: e.FenceKey(), Gen: 1}
	g, err := BeginAttempt(e, Fold(nil, nil), lease, 0)
	if err != nil {
		t.Fatal(err)
	}
	if g.Kind != ChunkGenStart || g.Seq != 1 {
		t.Fatalf("chunk = %+v", g)
	}
	if e.IsEnded() || e.State() != StateStopping {
		t.Fatalf("state = %s, want stopping until caller ends it", e.State())
	}
	h := Fold([]Chunk{g}, nil)
	if h.Sealed || !h.HasGenStart(1) {
		t.Fatalf("head = %+v", h)
	}
	endNow(t, e, h, lease, Outcome{Status: Cancelled, Reason: string(ParentCascade)})
	_, err = BeginAttempt(e, h, kernel.LeaseRef{Key: e.FenceKey(), Gen: 2}, 0)
	wantErr(t, err, ErrAlreadyEnded)
}

func TestAdvanceRoundsAndRoundCursor(t *testing.T) {
	chunks := []Chunk{
		{Seq: 1, Gen: 1, Round: 1, Kind: ChunkGenStart},
		{Seq: 2, Gen: 1, Round: 1, Kind: ChunkData, Payload: []byte(`{"type":"TEXT_MESSAGE_CONTENT"}`)},
		{Seq: 3, Gen: 1, Round: 2, Kind: ChunkRound},
		{Seq: 4, Gen: 1, Round: 2, Kind: ChunkData, Payload: []byte(`{"type":"TEXT_MESSAGE_END"}`)},
		{Seq: 5, Gen: 1, Round: 3, Kind: ChunkRound},
		{Seq: 6, Gen: 1, Round: 3, Kind: ChunkData, Payload: []byte(`{"type":"TOOL_CALL_END"}`)},
	}
	n := 0
	for i, c := range chunks {
		n = AdvanceRounds(n, c)
		want := []int{0, 0, 1, 2, 2, 3}[i]
		if n != want {
			t.Fatalf("after chunk %d (%s round %d): n = %d, want %d", i, c.Kind, c.Round, n, want)
		}
	}
	// Count never decreases on an earlier round replay or reset.
	if got := AdvanceRounds(n, Chunk{Seq: 1, Gen: 1, Round: 1, Kind: ChunkGenStart}); got != 3 {
		t.Fatalf("regressed count = %d, want 3", got)
	}

	// Stream head with LastRound at seq 5 -> RoundStart(6)=5, RoundCursor=(gen 1, offset 4).
	h := Fold([]Chunk{chunks[0], chunks[2], chunks[4]}, &chunks[5])
	if got := h.RoundStart(6); got != 5 {
		t.Fatalf("RoundStart(6) = %d, want 5", got)
	}
	if got := h.RoundCursor(); got != (kernel.Cursor{Gen: 1, Offset: 4}) {
		t.Fatalf("RoundCursor() = %+v, want {Gen:1 Offset:4}", got)
	}
	// Earlier show before LastRound falls back to GenStart at seq 1 -> PrimeCursor zero.
	if got := h.RoundStart(4); got != 1 {
		t.Fatalf("RoundStart(4) = %d, want 1", got)
	}
	if got := h.PrimeCursor(4); got != (kernel.Cursor{}) {
		t.Fatalf("PrimeCursor(4) = %+v, want zero", got)
	}
	// Voided preceding chunk falls back to zero cursor.
	voided := Fold([]Chunk{
		{Seq: 1, Gen: 1, Round: 1, Kind: ChunkGenStart},
		{Seq: 2, Gen: 1, Round: 2, Kind: ChunkRound},
		{Seq: 4, Gen: 2, Round: 2, Kind: ChunkGenStart},
	}, &Chunk{Seq: 5, Gen: 2, Round: 2, Kind: ChunkData})
	if got := voided.RoundStart(6); got != 4 {
		t.Fatalf("voided RoundStart(6) = %d, want 4", got)
	}
	if got := voided.RoundCursor(); got != (kernel.Cursor{}) {
		t.Fatalf("voided RoundCursor() = %+v, want zero", got)
	}
}
