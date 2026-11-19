package domain

import (
	"bytes"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

func chunk(seq kernel.Seq, data string) BodyChunk { return BodyChunk{Seq: seq, Data: []byte(data)} }

func TestAppendChunks(t *testing.T) {
	end := Completed()
	big := bytes.Repeat([]byte{'x'}, MaxChunkBytes)
	tests := []struct {
		name     string
		prior    int64
		expected kernel.Seq
		chunks   []BodyChunk
		want     error
		lastEnd  *Outcome
	}{
		{"contiguous", 0, 0, []BodyChunk{chunk(1, "a"), {Seq: 2, End: &end}}, nil, &end},
		{"gap", 0, 0, []BodyChunk{chunk(2, "a")}, ErrBodyGap, nil},
		{"after head", 0, 3, []BodyChunk{chunk(4, "a")}, nil, nil},
		{"end not last", 0, 0, []BodyChunk{{Seq: 1, End: &end}, chunk(2, "a")}, ErrInvalid, nil},
		{"chunk too large", 0, 0, []BodyChunk{{Seq: 1, Data: append(big, 'y')}}, ErrBodyTooLarge, nil},
		{"body truncated", MaxBodyBytes - 1, 0, []BodyChunk{{Seq: 1, Data: big}, chunk(2, "z")}, nil, &Outcome{Kind: OutcomeFailed, Failure: FailureTruncated}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := dispatchedCall(t, "exec.run", RouteRemote)
			c.bodyBytes = tt.prior
			got, err := AppendChunks(c, tt.expected, tt.chunks)
			if !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
			if err != nil {
				return
			}
			o, ended := Fold(got)
			if ended != (tt.lastEnd != nil) || (ended && o != *tt.lastEnd) || c.BodyEnded() != ended {
				t.Fatalf("fold %+v %v", o, ended)
			}
			if ended {
				if _, err := AppendChunks(c, got[len(got)-1].Seq, []BodyChunk{chunk(got[len(got)-1].Seq+1, "late")}); !errors.Is(err, ErrBodyEnded) {
					t.Fatalf("append after end: %v", err)
				}
			}
		})
	}
}

func TestSeqMapping(t *testing.T) {
	if DaemonSeq(3, 1) != 4 {
		t.Fatal("DaemonSeq")
	}
	if s, ok := LogSeq(3, 4); !ok || s != 1 {
		t.Fatalf("LogSeq(3,4) = %d %v", s, ok)
	}
	if _, ok := LogSeq(3, 3); ok {
		t.Fatal("LogSeq at base must be memory-delivered")
	}
}

func TestClassify(t *testing.T) {
	remote, m := dispatchedCall(t, "exec.run", RouteRemote)
	relay, _ := dispatchedCall(t, "httprelay.request", RouteLocal)
	exec, _ := dispatchedCall(t, "exec.run", RouteLocal)
	rebased, _ := dispatchedCall(t, "exec.run", RouteLocal)
	if err := rebased.Rebase(3, 0); err != nil {
		t.Fatal(err)
	}
	ended, _ := dispatchedCall(t, "exec.run", RouteRemote)
	ended.AbortCallerLost(t0)
	f := func(seq kernel.Seq, epoch Epoch) Frame {
		return Frame{From: m.ID(), Epoch: epoch, CallID: "c1", Seq: seq}
	}
	tests := []struct {
		name   string
		c      *Call
		head   kernel.Seq
		waiter bool
		f      Frame
		want   Verdict
	}{
		{"remote first chunk", remote, 0, false, f(1, 5), Verdict{Kind: VerdictAppend}},
		{"remote first chunk not 1", remote, 0, false, f(2, 5), Verdict{Kind: VerdictGap}},
		{"remote resent", remote, 2, false, f(2, 5), Verdict{Kind: VerdictDupAck}},
		{"newer epoch accepted", remote, 2, false, f(3, 6), Verdict{Kind: VerdictAppend}},
		{"stale epoch dropped", remote, 0, false, f(1, 4), Verdict{Kind: VerdictDrop}},
		{"wrong machine dropped", remote, 0, false, Frame{From: "x", Epoch: 5, Seq: 1}, Verdict{Kind: VerdictDrop}},
		{"memory waiter", relay, 0, true, f(4, 5), Verdict{Kind: VerdictDeliver}},
		{"memory waiter, any op", exec, 0, true, f(4, 5), Verdict{Kind: VerdictDeliver}},
		{"memory switches to log at last ack", relay, 0, false, f(4, 5), Verdict{Kind: VerdictAppend, Base: 3}},
		{"memory switches to log, any op", exec, 0, false, f(4, 5), Verdict{Kind: VerdictAppend, Base: 3}},
		{"rebased next", rebased, 1, false, f(5, 5), Verdict{Kind: VerdictAppend, Base: 3}},
		{"rebased dup", rebased, 1, false, f(4, 5), Verdict{Kind: VerdictDupAck}},
		{"ended call", ended, 0, false, f(1, 5), Verdict{Kind: VerdictIgnoreAck}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Classify(tt.c, tt.head, tt.waiter, tt.f); got != tt.want {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestRebase(t *testing.T) {
	remote, _ := dispatchedCall(t, "exec.run", RouteRemote)
	if err := remote.Rebase(2, 0); !errors.Is(err, ErrBaseFixed) {
		t.Fatalf("remote non-zero base: %v", err)
	}
	relay, _ := dispatchedCall(t, "exec.run", RouteLocal)
	if err := relay.Rebase(2, 0); err != nil {
		t.Fatal(err)
	}
	if err := relay.Rebase(2, 1); err != nil {
		t.Fatalf("same base again: %v", err)
	}
	if err := relay.Rebase(3, 1); !errors.Is(err, ErrBaseFixed) {
		t.Fatalf("second base: %v", err)
	}
}
