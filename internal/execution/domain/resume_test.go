package domain

import (
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// Stream: 1 GenStart(g1,r1) 2 data 3 data | 4 GenStart(g2,r1) 5 data 6 Seal.
func resumeStream() []Chunk {
	return []Chunk{
		{Seq: 1, Gen: 1, Round: 1, Kind: ChunkGenStart},
		{Seq: 2, Gen: 1, Round: 1, Kind: ChunkData},
		{Seq: 3, Gen: 1, Round: 1, Kind: ChunkData},
		{Seq: 4, Gen: 2, Round: 1, Kind: ChunkGenStart},
		{Seq: 5, Gen: 2, Round: 1, Kind: ChunkData},
		{Seq: 6, Gen: 2, Round: 1, Kind: ChunkSeal, Outcome: Outcome{Status: Completed}},
	}
}

func TestResume(t *testing.T) {
	all := resumeStream()
	sealed := Fold(nil, nil).Advance(all)
	open := Fold(nil, nil).Advance(all[:5])
	firstGen := Fold(nil, nil).Advance(all[:3])
	tests := []struct {
		name string
		c    kernel.Cursor
		h    StreamHead
		want ResumePlan
		err  error
	}{
		{"zero cursor reads from 1", kernel.Cursor{}, open, ResumePlan{ResumeRead, 1}, nil},
		{"zero cursor on empty stream waits", kernel.Cursor{}, Fold(nil, nil), ResumePlan{ResumeWait, 1}, nil},
		{"same gen continues", kernel.Cursor{Gen: 2, Offset: 4}, open, ResumePlan{ResumeRead, 5}, nil},
		{"old gen past the new GenStart rereads it", kernel.Cursor{Gen: 1, Offset: 5}, open, ResumePlan{ResumeRead, 4}, nil},
		{"old gen before the new GenStart continues", kernel.Cursor{Gen: 1, Offset: 2}, open, ResumePlan{ResumeRead, 3}, nil},
		{"at tail waits", kernel.Cursor{Gen: 2, Offset: 5}, open, ResumePlan{ResumeWait, 6}, nil},
		{"ahead of durable tail waits", kernel.Cursor{Gen: 1, Offset: 7}, firstGen, ResumePlan{ResumeWait, 8}, nil},
		{"read the seal", kernel.Cursor{Gen: 2, Offset: 6}, sealed, ResumePlan{Mode: ResumeDone}, nil},
		{"gen does not match seq", kernel.Cursor{Gen: 2, Offset: 2}, open, ResumePlan{}, ErrInvalidCursor},
		{"past the seal", kernel.Cursor{Gen: 2, Offset: 9}, sealed, ResumePlan{}, ErrInvalidCursor},
		{"offset without gen", kernel.Cursor{Offset: 3}, open, ResumePlan{}, ErrInvalidCursor},
		{"negative", kernel.Cursor{Gen: -1, Offset: 1}, open, ResumePlan{}, ErrInvalidCursor},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Resume(tc.c, tc.h)
			wantErr(t, err, tc.err)
			if got != tc.want {
				t.Fatalf("Resume = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestFoldFromControlAndTail(t *testing.T) {
	all := resumeStream()
	var control []Chunk
	for _, c := range all[:5] {
		if c.Control() {
			control = append(control, c)
		}
	}
	tail := all[4]
	got := Fold(control, &tail)
	want := Fold(nil, nil).Advance(all[:5])
	if got.Gen != want.Gen || got.Tail != want.Tail || got.Next != want.Next || got.Round != want.Round || len(got.GenStarts) != 2 {
		t.Fatalf("Fold = %+v, want %+v", got, want)
	}
	if !Voided(all[2], want) || Voided(all[4], want) {
		t.Fatal("the reset round of gen 1 must be void, gen 2 data must not")
	}
}
