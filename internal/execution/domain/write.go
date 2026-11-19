package domain

import (
	"fmt"

	"github.com/mochyai/mochy/internal/kernel"
)

// Open produces the GenStart of a new gen at round. Only BeginAttempt
// calls it.
func Open(h StreamHead, fenceKey string, lease kernel.LeaseRef, round int) (Chunk, error) {
	if err := checkFence(h, fenceKey, lease); err != nil {
		return Chunk{}, err
	}
	if lease.Gen <= h.Gen {
		return Chunk{}, fmt.Errorf("%w: gen %d not past %d", ErrStaleGen, lease.Gen, h.Gen)
	}
	return Chunk{Seq: h.Next, Gen: lease.Gen, Round: round, Kind: ChunkGenStart}, nil
}

// Emit numbers payloads as Data chunks of round from h.Next on.
func Emit(h StreamHead, fenceKey string, lease kernel.LeaseRef, round int, payloads [][]byte) ([]Chunk, error) {
	if err := checkWrite(h, fenceKey, lease); err != nil {
		return nil, err
	}
	if round < h.Round {
		return nil, fmt.Errorf("%w: round %d below %d", ErrRoundRegress, round, h.Round)
	}
	return Number(h, lease.Gen, round, payloads), nil
}

// OpenRound produces the Round chunk that opens round after node after:
// Data chunks numbered from then on carry round. round may repeat the open
// round (the first round of an attempt is the GenStart's) but not fall below it.
func OpenRound(h StreamHead, fenceKey string, lease kernel.LeaseRef, round int, after kernel.NodeID) (Chunk, error) {
	if err := checkWrite(h, fenceKey, lease); err != nil {
		return Chunk{}, err
	}
	if round < h.Round {
		return Chunk{}, fmt.Errorf("%w: round %d below %d", ErrRoundRegress, round, h.Round)
	}
	return Chunk{Seq: h.Next, Gen: lease.Gen, Round: round, Kind: ChunkRound, After: after}, nil
}

// Number is the pure numbering of payloads as consecutive Data chunks.
func Number(h StreamHead, gen int64, round int, payloads [][]byte) []Chunk {
	cs := make([]Chunk, len(payloads))
	for i, p := range payloads {
		cs[i] = Chunk{Seq: h.Next + int64(i), Gen: gen, Round: round, Kind: ChunkData, Payload: p}
	}
	return cs
}

// Seal produces the final chunk carrying o.
func Seal(h StreamHead, fenceKey string, lease kernel.LeaseRef, o Outcome) (Chunk, error) {
	if err := checkWrite(h, fenceKey, lease); err != nil {
		return Chunk{}, err
	}
	if err := o.Validate(); err != nil {
		return Chunk{}, err
	}
	return Chunk{Seq: h.Next, Gen: lease.Gen, Round: h.Round, Kind: ChunkSeal, Outcome: o}, nil
}

func checkWrite(h StreamHead, fenceKey string, lease kernel.LeaseRef) error {
	if err := checkFence(h, fenceKey, lease); err != nil {
		return err
	}
	if lease.Gen < h.Gen {
		return fmt.Errorf("%w: gen %d behind %d", ErrStaleGen, lease.Gen, h.Gen)
	}
	if !h.HasGenStart(lease.Gen) {
		return fmt.Errorf("%w: gen %d", ErrNoGenStart, lease.Gen)
	}
	return nil
}

// AttemptRound is the round of a new attempt's GenStart. round 0 continues
// after the head and voids nothing. round > 0 is the caller's
// CommittedRounds+1; it must not fall below what the stream proves
// committed, the latest GenStart's round minus one.
func AttemptRound(h StreamHead, round int) (int, error) {
	switch {
	case round < 0:
		return 0, fmt.Errorf("%w: round %d", ErrRoundRegress, round)
	case round == 0:
		return h.Round + 1, nil
	}
	if n := len(h.GenStarts); n > 0 && round <= h.GenStarts[n-1].Round-1 {
		return 0, fmt.Errorf("%w: round %d at or below committed %d", ErrRoundRegress, round, h.GenStarts[n-1].Round-1)
	}
	return round, nil
}

// BeginAttempt opens a new gen on e's stream at round (see AttemptRound).
func BeginAttempt(e *Execution, h StreamHead, lease kernel.LeaseRef, round int) (Chunk, error) {
	if e.IsEnded() {
		return Chunk{}, ErrAlreadyEnded
	}
	r, err := AttemptRound(h, round)
	if err != nil {
		return Chunk{}, err
	}
	return Open(h, e.s.FenceKey, lease, r)
}
